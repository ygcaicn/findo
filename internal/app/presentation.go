package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"
)

type entryPresentation struct {
	labels            []string
	metadata          map[string]string
	resolverErrors    []string
	ready             bool
	icon              string
	badges            []string
	name              string
	secondary         string
	tip               string
	category          string
	format            string
	projectName       string
	projectPath       string
	projectShort      string
	nameTemplate      string
	fallbackTemplate  string
	secondaryTemplate string
	tipTemplate       string
	templateRules     [4]string
	treeContext       *treePresentationContext
}
type presentationClassifier struct {
	treeBound bool
	labels    []string
	id        string
	spec      classifierSpec
	when      listSearch
}
type presentationEngine struct {
	classifiers []presentationClassifier
	badges      map[string]badgeSpec
	home        string
}
type projectIdentity struct{ name, path string }
type presentationSession struct {
	labelSets map[labelSetKey][]string
	engine    *presentationEngine
	projects  map[string]projectIdentity
	metadata  map[string]any
	resolved  map[string]metadataResolution
}

type metadataResolution struct {
	values map[string]string
	err    error
}

func textValue(value string) *string         { return &value }
func badgeValues(values ...string) *[]string { return &values }
func builtinPresentation() (map[string]classifierSpec, map[string]badgeSpec) {
	classifiers := map[string]classifierSpec{}
	add := func(id, when, icon, category, tip string, priority int) {
		classifiers[id] = classifierSpec{Namespace: "core", When: when, Priority: &priority, Category: category, Display: displaySpec{Icon: textValue(icon), Tip: textValue(tip)}}
	}
	add("file", "type:f", "📄", "file", tr("普通文件"), 0)
	add("directory", "type:d", "📁", "directory", tr("文件夹"), 0)
	add("document", "rule:doc", "📄", "document", tr("文档"), 10)
	add("photo", "rule:photo", "🖼️", "image", tr("图片"), 10)
	add("audio", "rule:audio", "🎵", "audio", tr("音频文件"), 10)
	add("video", "rule:video", "🎬", "video", tr("视频文件"), 10)
	add("pdf", "type:f re:\\.pdf$", "📕", "document.pdf", tr("PDF 文档"), 30)
	add("markdown", "type:f re:\\.(md|markdown)$", "📝", "document.markdown", tr("Markdown 文档"), 30)
	add("sqlite", "type:f re:\\.(sqlite|sqlite3|db)$", "🗃️", "database.sqlite", tr("数据库文件"), 30)
	add("archive", "type:f re:\\.(zip|gz|bz2|xz|zst|7z|rar|tar|tgz)$", "🗜️", "archive", tr("压缩文件"), 30)
	add("generic-cache", "type:d re:/(cache|caches|\\.cache)$", "🗂️", "cache", tr("缓存目录"), 40)
	project := func(id, when, icon, category, tip string, markers []string, name *metadataName) {
		add(id, when, icon, category, tip, 200)
		classifier := classifiers[id]
		classifier.Project = &projectSpec{Resolver: "ancestor", Markers: markers, NameFrom: name}
		classifier.Display.Badges = badgeValues("rebuildable")
		classifier.Labels = badgeValues("cleanable", "rebuildable")
		classifier.Display.Name = textValue("{project.name}")
		classifier.Display.Fallback = textValue("{entry.parent.name}")
		classifier.Display.Secondary = textValue("{entry.name}")
		classifiers[id] = classifier
	}
	project("node-dependencies", "rule:node_modules", "📦", "dependencies.node", tr("Node.js 项目依赖 · 可按依赖声明重建"), []string{"package.json", ".git"}, &metadataName{File: "package.json", Field: "name"})
	project("python-environment", "rule:venv", "🐍", "environment.python", tr("Python 虚拟环境 · 可按依赖声明重建"), []string{"pyproject.toml", "setup.py", "requirements.txt", ".git"}, &metadataName{File: "pyproject.toml", Field: "project.name"})
	project("python-cache", "rule:python-cache or rule:python-bytecode", "🐍", "cache.python", tr("Python 运行或工具缓存"), []string{"pyproject.toml", "setup.py", "requirements.txt", ".git"}, &metadataName{File: "pyproject.toml", Field: "project.name"})
	project("python-build", "rule:python-build", "🐍", "build.python", tr("Python 构建产物"), []string{"pyproject.toml", "setup.py", "setup.cfg", "Pipfile"}, &metadataName{File: "pyproject.toml", Field: "project.name"})
	project("rust-cache", "rule:rust", "🦀", "cache.rust", tr("Rust 编译产物"), []string{"Cargo.toml"}, &metadataName{File: "Cargo.toml", Field: "package.name"})
	project("swift-cache", "rule:swift", "🔨", "cache.swift", tr("Swift 编译产物"), []string{"Package.swift"}, nil)
	project("gradle-cache", "rule:gradle", "🔨", "cache.gradle", tr("Gradle 项目编译缓存"), []string{"settings.gradle", "settings.gradle.kts", "build.gradle", "build.gradle.kts"}, nil)
	project("node-build-cache", "rule:node-build", "📦", "cache.node", tr("前端项目编译缓存"), []string{"package.json", ".git"}, &metadataName{File: "package.json", Field: "name"})
	project("xcode-cache", "rule:xcode", "🔨", "cache.xcode", tr("Xcode 编译产物或共享缓存"), []string{"*.xcodeproj", "*.xcworkspace"}, nil)
	xcode := classifiers["xcode-cache"]
	xcode.Project.Resolver = "xcode-workspace"
	xcode.Display.Fallback = textValue("{entry.name}")
	classifiers["xcode-cache"] = xcode
	add("package-cache", "rule:package-cache", "📦", "cache.packages", tr("包管理器共享下载缓存"), 210)
	packages := classifiers["package-cache"]
	packages.Display.Badges = badgeValues("rebuildable", "shared")
	packages.Labels = badgeValues("cleanable", "rebuildable", "shared")
	classifiers["package-cache"] = packages
	return classifiers, map[string]badgeSpec{
		"rebuildable": {Icon: "🧹", Label: tr("可重建"), Tip: tr("可按项目或依赖声明重新生成")},
		"shared":      {Icon: "👥", Label: tr("共享"), Tip: tr("多个项目共享的缓存")},
	}
}

var displayVariable = regexp.MustCompile(`\{([^{}]+)\}`)
var displayFields = map[string]bool{
	"entry.name": true, "entry.stem": true, "entry.parent.name": true, "entry.path": true,
	"project.name": true, "project.path": true, "project.short_path": true, "category": true, "format": true,
}

func validateTemplate(value *string) error {
	if value == nil {
		return nil
	}
	for _, match := range displayVariable.FindAllStringSubmatch(*value, -1) {
		if !displayFields[match[1]] && !(strings.HasPrefix(match[1], "meta.") && metadataField.MatchString(strings.TrimPrefix(match[1], "meta."))) {
			return fmt.Errorf(tr("未知展示字段 {%s}"), match[1])
		}
	}
	stripped := displayVariable.ReplaceAllString(*value, "")
	if strings.ContainsAny(stripped, "{}") {
		return fmt.Errorf("%s", tr("展示模板的括号不完整"))
	}
	return nil
}
func newPresentationEngine(configuration appConfiguration, catalog *ruleCatalog) (*presentationEngine, error) {
	engine := &presentationEngine{badges: map[string]badgeSpec{}, home: catalog.home}
	for id, badge := range configuration.Badges {
		badge.Icon = safeIcon(badge.Icon)
		badge.Label = safeText(badge.Label)
		badge.Tip = safeText(badge.Tip)
		engine.badges[id] = badge
	}
	for id, spec := range presentationClassifiers(configuration, catalog) {
		if spec.inlineRule == "" && !validQualifiedRuleName(id) {
			return nil, fmt.Errorf(tr("无效识别器 id：%s"), id)
		}
		when, err := parseListSearchWithRules(spec.When, catalog.inNamespace(spec.Namespace))
		if err != nil {
			return nil, fmt.Errorf(tr("识别器 %s：%w"), id, err)
		}
		bindTreeQueryReferences(when.node, catalog)
		if queryUsesLabels(when.node, catalog) {
			return nil, fmt.Errorf(tr("识别器 %s 的 when 不能依赖 label:，以避免循环识别"), id)
		}
		if when.node == nil {
			return nil, fmt.Errorf(tr("识别器 %s 需要 when"), id)
		}
		if spec.Resolver != nil {
			if err := spec.Resolver.validate(); err != nil {
				return nil, fmt.Errorf(tr("识别器 %s：%w"), id, err)
			}
		}
		for _, template := range spec.Display.templates() {
			validate := validateTemplate
			if spec.inlineNode != nil {
				validate = validateTreeTemplate
			}
			if err := validate(template); err != nil {
				return nil, fmt.Errorf(tr("识别器 %s：%w"), id, err)
			}
		}
		if spec.Display.Badges != nil {
			for _, badge := range *spec.Display.Badges {
				if _, ok := engine.badges[badge]; !ok {
					return nil, fmt.Errorf(tr("识别器 %s 引用了未知 badge %s"), id, badge)
				}
			}
		}
		if spec.Project != nil {
			switch spec.Project.Resolver {
			case "ancestor", "xcode-workspace":
			default:
				return nil, fmt.Errorf(tr("识别器 %s：未知 project resolver %s"), id, spec.Project.Resolver)
			}
			for _, marker := range spec.Project.Markers {
				if filepath.Base(marker) != marker || marker == ".." {
					return nil, fmt.Errorf("%s", tr("项目 marker 必须是名称模式"))
				}
				if _, err := filepath.Match(marker, ""); err != nil {
					return nil, err
				}
			}
			if name := spec.Project.NameFrom; name != nil {
				clean := filepath.Clean(name.File)
				if clean == "." || clean == ".." || filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || name.Field == "" {
					return nil, fmt.Errorf(tr("识别器 %s：无效 name_from"), id)
				}
			}
		}
		spec.Display = sanitizeDisplay(spec.Display)
		var labels []string
		if spec.Category != "" {
			labels = appendLabel(labels, spec.Category)
			for _, part := range strings.Split(spec.Category, ".") {
				labels = appendLabel(labels, part)
			}
		}
		if spec.Labels != nil {
			for _, label := range *spec.Labels {
				if strings.TrimSpace(label) == "" {
					return nil, fmt.Errorf(tr("识别器 %s 的 labels 不能为空字符串"), id)
				}
				labels = appendLabel(labels, label)
			}
		}
		engine.classifiers = append(engine.classifiers, presentationClassifier{id: id, spec: spec, when: when, labels: labels, treeBound: queryUsesTree(when.node, catalog, map[string]bool{})})
	}
	for id, badge := range engine.badges {
		if !validQualifiedRuleName(id) || badge.Label == "" {
			return nil, fmt.Errorf(tr("无效 badge：%s"), id)
		}
	}
	sort.Slice(engine.classifiers, func(i, j int) bool {
		a, b := engine.classifiers[i], engine.classifiers[j]
		if a.spec.user != b.spec.user {
			return !a.spec.user
		}
		priorityA, priorityB := 0, 0
		if a.spec.Priority != nil {
			priorityA = *a.spec.Priority
		}
		if b.spec.Priority != nil {
			priorityB = *b.spec.Priority
		}
		if priorityA != priorityB {
			return priorityA < priorityB
		}
		inlineA, inlineB := a.spec.inlineRule != "", b.spec.inlineRule != ""
		if inlineA != inlineB {
			return inlineA
		}
		if inlineA {
			depthA, depthB := 1, 1
			if a.spec.inlineNode != nil {
				depthA = len(treeChain(a.spec.inlineNode))
			}
			if b.spec.inlineNode != nil {
				depthB = len(treeChain(b.spec.inlineNode))
			}
			if depthA != depthB {
				return depthA < depthB
			}
		}
		return a.id < b.id
	})
	return engine, nil
}
func (engine *presentationEngine) session() *presentationSession {
	return &presentationSession{labelSets: map[labelSetKey][]string{}, engine: engine, projects: map[string]projectIdentity{}, metadata: map[string]any{}, resolved: map[string]metadataResolution{}}
}

func (session *presentationSession) resolveMetadata(ctx context.Context, file fileEntry, spec resolverSpec) metadataResolution {
	key := spec.key() + "\x00" + file.path
	if result, ok := session.resolved[key]; ok {
		return result
	}
	kind := "file"
	if file.isDirectory() {
		kind = "directory"
	}
	response, err := spec.run(ctx, resolverRequest{Operation: "metadata", Home: session.engine.home,
		Entry: &resolverEntry{Path: file.path, Name: file.name, Type: kind, Size: file.size}})
	result := metadataResolution{values: response.Values, err: err}
	session.resolved[key] = result
	return result
}
func (session *presentationSession) metadataValue(ctx context.Context, path, field string) string {
	document, ok := session.metadata[path]
	if !ok {
		session.metadata[path] = nil
		file, err := os.Open(path)
		if err != nil {
			return ""
		}
		data, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
		_ = file.Close()
		if err != nil || len(data) > 1024*1024 {
			return ""
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".toml":
			err = toml.Unmarshal(data, &document)
		case ".yaml", ".yml":
			err = yaml.Unmarshal(data, &document)
		case ".plist":
			if runtime.GOOS != "darwin" {
				return ""
			}
			data, err = exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", path).Output()
			if err == nil {
				err = json.Unmarshal(data, &document)
			}
		default:
			err = json.Unmarshal(data, &document)
		}
		if err != nil {
			return ""
		}
		session.metadata[path] = document
	}
	value := document
	for _, key := range strings.Split(field, ".") {
		object, ok := value.(map[string]any)
		if !ok {
			return ""
		}
		value = object[key]
	}
	if result, ok := value.(string); ok {
		return strings.TrimSpace(result)
	}
	return ""
}
func (session *presentationSession) project(ctx context.Context, file fileEntry, spec projectSpec) projectIdentity {
	encoded, _ := json.Marshal(spec)
	start := filepath.Dir(file.path)
	key := start + "\x00" + string(encoded)
	if spec.Resolver == "xcode-workspace" {
		key = file.path + "\x00" + string(encoded)
	}
	if identity, ok := session.projects[key]; ok {
		return identity
	}
	identity := projectIdentity{}
	if spec.Resolver == "xcode-workspace" {
		workspace := projectFromPlist(ctx, file.path, appRule{ProjectPlist: "info.plist", ProjectKey: "WorkspacePath"})
		if workspace != "" {
			identity = projectIdentity{name: strings.TrimSuffix(filepath.Base(workspace), filepath.Ext(workspace)), path: filepath.Dir(workspace)}
			session.projects[key] = identity
			return identity
		}
		if file.project != "" && (file.category != tr("find 匹配目录") || hasProjectMarkerContext(ctx, file.project, spec.Markers)) {
			identity = projectIdentity{name: file.projectTitle, path: file.project}
			if identity.name == "" {
				identity.name = filepath.Base(identity.path)
			}
			session.projects[key] = identity
			return identity
		}
	}
	for current := start; ; current = filepath.Dir(current) {
		if hasProjectMarkerContext(ctx, current, spec.Markers) {
			identity.path = current
			break
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	if identity.path == "" {
		if file.project != "" {
			identity.path = file.project
		} else if spec.Resolver != "xcode-workspace" {
			identity.path = start
		}
	}
	if identity.path != "" {
		identity.name = filepath.Base(identity.path)
		if spec.NameFrom != nil {
			if name := session.metadataValue(ctx, filepath.Join(identity.path, spec.NameFrom.File), spec.NameFrom.Field); name != "" {
				identity.name = name
			}
		}
	}
	session.projects[key] = identity
	return identity
}
func basePresentation(file fileEntry) entryPresentation {
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(file.name)), ".")
	icon := "📄"
	name := file.name
	category := "file"
	if file.isDirectory() {
		icon = "📁"
		category = "directory"
		name = strings.TrimRight(file.name, "/") + "/"
		format = ""
	}
	return entryPresentation{ready: true, icon: icon, name: name, category: category, format: format}
}
func (session *presentationSession) apply(ctx context.Context, file *fileEntry, now time.Time) {
	view := basePresentation(*file)
	cacheLabels := len(session.engine.classifiers) <= 64
	var matchedLabels uint64
	if !cacheLabels {
		view.labels = appendLabel(view.labels, view.category)
		if view.format != "" {
			view.labels = appendLabel(view.labels, view.format)
		}
	}
	if file.foldedPath == "" {
		file.foldedPath = strings.ToLower(file.path)
	}
	entry := searchEntry{full: file.path, folded: file.foldedPath, file: *file, now: now, ruleMemo: &ruleMemo{known: file.ruleKnown, matched: file.ruleMatched}}

	for index, classifier := range session.engine.classifiers {
		if classifier.treeBound && !file.treeReady || !classifier.when.match(entry) {
			continue
		}
		spec := classifier.spec
		if cacheLabels {
			matchedLabels |= uint64(1) << uint(index)
		} else {
			for _, label := range classifier.labels {
				view.labels = appendLabel(view.labels, label)
			}
		}
		if spec.Resolver != nil {
			result := session.resolveMetadata(ctx, *file, *spec.Resolver)
			if result.err != nil {
				view.resolverErrors = append(view.resolverErrors, classifier.id+": "+safeText(result.err.Error()))
			} else {
				if view.metadata == nil {
					view.metadata = map[string]string{}
				}
				for key, value := range result.values {
					view.metadata[key] = safeText(value)
				}
			}
		}
		if spec.Category != "" {
			view.category = spec.Category
		}
		if spec.Project != nil {
			project := session.project(ctx, *file, *spec.Project)
			view.projectName, view.projectPath = project.name, project.path
		}
		display := spec.Display.localized()
		if display.Icon != nil {
			view.icon = *display.Icon
		}
		if display.Badges != nil {
			for _, id := range *display.Badges {
				if !containsString(view.badges, id) {
					view.badges = append(view.badges, id)
				}
			}
		}
		if display.Name != nil {
			view.nameTemplate = *display.Name
			view.templateRules[0] = inlineTemplateRule(spec, *display.Name)
		}
		if display.Fallback != nil {
			view.fallbackTemplate = *display.Fallback
			view.templateRules[1] = inlineTemplateRule(spec, *display.Fallback)
		}
		if display.Secondary != nil {
			view.secondaryTemplate = *display.Secondary
			view.templateRules[2] = inlineTemplateRule(spec, *display.Secondary)
		}
		if display.Tip != nil {
			view.tipTemplate = *display.Tip
			view.templateRules[3] = inlineTemplateRule(spec, *display.Tip)
		}
	}
	if cacheLabels {
		view.labels = session.labelsFor(*file, view.format, matchedLabels)
	}
	file.presentation = view
	renderEntryPresentation(file)
}
func entryFields(file fileEntry) map[string]string {
	view := file.presentation
	fields := map[string]string{
		"entry.name": file.name, "entry.stem": strings.TrimSuffix(file.name, filepath.Ext(file.name)),
		"entry.parent.name": filepath.Base(filepath.Dir(file.path)), "entry.path": file.path,
		"project.name": view.projectName, "project.path": view.projectPath, "project.short_path": view.projectShort,
		"category": view.category, "format": view.format,
	}
	for key, value := range view.metadata {
		fields["meta."+key] = value
	}
	return fields
}
func renderTemplate(template string, fields map[string]string) string {
	if !strings.Contains(template, "{") {
		return template
	}
	return safeText(displayVariable.ReplaceAllStringFunc(template, func(token string) string { return fields[token[1:len(token)-1]] }))
}
func renderEntryPresentation(file *fileEntry) {
	view := &file.presentation
	var fields map[string]string
	if strings.Contains(view.nameTemplate, "{") || strings.Contains(view.fallbackTemplate, "{") || strings.Contains(view.secondaryTemplate, "{") || strings.Contains(view.tipTemplate, "{") {
		fields = entryFields(*file)
	}
	if view.nameTemplate != "" {
		view.name = renderPresentationTemplate(*file, view.nameTemplate, view.templateRules[0], fields)
		if strings.TrimSpace(view.name) == "" {
			view.name = renderPresentationTemplate(*file, view.fallbackTemplate, view.templateRules[1], fields)
		}
		if strings.TrimSpace(view.name) == "" {
			view.name = file.name
		}
	}
	view.secondary = renderPresentationTemplate(*file, view.secondaryTemplate, view.templateRules[2], fields)
	view.tip = renderPresentationTemplate(*file, view.tipTemplate, view.templateRules[3], fields)
	if len(view.resolverErrors) > 0 {
		if view.tip != "" {
			view.tip += " · "
		}
		view.tip += strings.Join(view.resolverErrors, " · ")
	}

}
func finalizePresentations(files []fileEntry) {
	type displayKey struct{ name, secondary string }
	type conflict struct {
		firstParent string
		parents     map[string]bool
	}
	projects := map[string]bool{}
	for index := range files {
		if path := files[index].presentation.projectPath; path != "" {
			projects[path] = true
		}
	}
	short := uniquePathLabels(projects)
	duplicates := map[displayKey]conflict{}
	for index := range files {
		file := &files[index]
		if !file.presentation.ready {
			file.presentation = basePresentation(*file)
		}
		file.presentation.projectShort = short[file.presentation.projectPath]
		renderEntryPresentation(file)
		key := displayKey{file.presentation.name, file.presentation.secondary}
		parent := filepath.Dir(file.path)
		group, exists := duplicates[key]
		if !exists {
			duplicates[key] = conflict{firstParent: parent}
		} else if parent != group.firstParent {
			if group.parents == nil {
				group.parents = map[string]bool{group.firstParent: true}
			}
			group.parents[parent] = true
			duplicates[key] = group
		}
	}
	contextLabels := map[displayKey]map[string]string{}
	for key, group := range duplicates {
		if group.parents != nil {
			contextLabels[key] = uniquePathLabels(group.parents)
		}
	}
	for index := range files {
		file := &files[index]
		key := displayKey{file.presentation.name, file.presentation.secondary}
		if duplicates[key].parents != nil {
			context := contextLabels[key][filepath.Dir(file.path)]
			if file.presentation.name == filepath.Base(filepath.Dir(file.path)) {
				file.presentation.name = context
				continue
			}
			if file.presentation.secondary != "" {
				context += " · " + file.presentation.secondary
			}
			file.presentation.secondary = context
		}
	}
	for index := range files {
		files[index].sortName = strings.ToLower(files[index].displayName())
	}
}
func sanitizeDisplay(display displaySpec) displaySpec {
	clean := func(value *string) *string {
		if value == nil {
			return nil
		}
		return textValue(safeText(*value))
	}
	if display.Icon != nil {
		display.Icon = textValue(safeIcon(*display.Icon))
	}
	display.Name = clean(display.Name)
	display.Fallback = clean(display.Fallback)
	display.Secondary = clean(display.Secondary)
	display.Tip = clean(display.Tip)
	return display
}

func (engine *presentationEngine) marks(file fileEntry, mode string) string {
	view := file.presentation
	if !view.ready {
		view = basePresentation(file)
	}
	if mode == "none" {
		return ""
	}
	icon := view.icon
	if mode == "text" {
		icon = "F"
		if file.isDirectory() {
			icon = "D"
		}
		if file.groupKey != "" {
			icon = "G"
		}
		labels := map[string]string{"document.pdf": "PDF", "image": "IMG", "video": "VID", "audio": "AUD", "dependencies.node": "N", "environment.python": "PY", "cache.python": "PY", "cache.rust": "RS", "cache.xcode": "X", "archive": "ZIP", "database.sqlite": "DB"}
		if label := labels[view.category]; label != "" {
			icon = label
		}
	}
	for _, id := range view.badges {
		if mode == "text" {
			icon += "*"
		} else if engine != nil {
			icon += engine.badges[id].Icon
		}
	}
	return icon
}
func (engine *presentationEngine) badgeLabels(file fileEntry) string {
	if engine == nil {
		return ""
	}
	var labels []string
	for _, id := range file.presentation.badges {
		if badge, ok := engine.badges[id]; ok {
			labels = append(labels, badge.Label)
		}
	}
	return safeText(strings.Join(labels, " · "))
}

// ZWJ is part of valid emoji grapheme clusters. Other formatting/control
// characters stay sanitized, including bidi controls and escape sequences.
func safeIcon(value string) string {
	return strings.Map(func(character rune) rune {
		if character == '\u200d' {
			return character
		}
		if unicode.IsControl(character) || unicode.Is(unicode.Cf, character) {
			return '�'
		}
		return character
	}, strings.ToValidUTF8(value, "�"))
}
