package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type rootSpec struct {
	Prune    string `json:"prune,omitempty"`
	parent   *rootSpec
	Mode     string        `json:"mode,omitempty"`
	Paths    []string      `json:"paths,omitempty"`
	Resolver *resolverSpec `json:"resolver,omitempty"`
}
type selectExpression string

const selectAll selectExpression = "\x00all"

func (value *selectExpression) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("true")) {
		*value = selectAll
		return nil
	}
	if bytes.Equal(data, []byte("false")) {
		*value = ""
		return nil
	}
	var query string
	if err := json.Unmarshal(data, &query); err != nil {
		return fmt.Errorf("%s", tr("select 条件需要表达式字符串或 true/false"))
	}
	if strings.TrimSpace(query) == "" {
		return fmt.Errorf("%s", tr("select 表达式不能为空；可用 false 禁用"))
	}
	*value = selectExpression(query)
	return nil
}
func (value selectExpression) MarshalJSON() ([]byte, error) {
	if value == selectAll {
		return []byte("true"), nil
	}
	if value == "" {
		return []byte("false"), nil
	}
	return json.Marshal(string(value))
}

type sourceSelection struct {
	Files       selectExpression `json:"files,omitempty"`
	Directories selectExpression `json:"directories,omitempty"`
}
type sourceSpec struct {
	Roots  rootSpec        `json:"roots,omitempty"`
	Select sourceSelection `json:"select"`
}
type metadataName struct {
	File  string `json:"file"`
	Field string `json:"field"`
}
type projectSpec struct {
	Resolver string        `json:"resolver"`
	Markers  []string      `json:"markers,omitempty"`
	NameFrom *metadataName `json:"name_from,omitempty"`
}
type displaySpec struct {
	translations map[string]ruleDescription
	Icon         *string   `json:"icon,omitempty"`
	Badges       *[]string `json:"badges,omitempty"`
	Name         *string   `json:"name,omitempty"`
	Fallback     *string   `json:"fallback,omitempty"`
	Secondary    *string   `json:"secondary,omitempty"`
	Tip          *string   `json:"tip,omitempty"`
}
type classifierSpec struct {
	inlineRule string
	inlineNode *ruleTreeNode
	Namespace  string        `json:"-"`
	Labels     *[]string     `json:"labels,omitempty"`
	When       string        `json:"when,omitempty"`
	Priority   *int          `json:"priority,omitempty"`
	Category   string        `json:"category,omitempty"`
	Project    *projectSpec  `json:"project,omitempty"`
	Resolver   *resolverSpec `json:"resolver,omitempty"`
	Display    displaySpec   `json:"display,omitempty"`
	user       bool
}
type badgeSpec struct {
	Icon  string `json:"icon"`
	Label string `json:"label"`
	Tip   string `json:"tip,omitempty"`
}
type configDocument struct {
	Description ruleDescription           `json:"description,omitempty"`
	Namespace   string                    `json:"namespace,omitempty"`
	Extends     []ruleExtension           `json:"extends,omitempty"`
	Version     int                       `json:"version"`
	Rules       map[string]appPreset      `json:"rules,omitempty"`
	Classifiers map[string]classifierSpec `json:"classifiers,omitempty"`
	Badges      map[string]badgeSpec      `json:"badges,omitempty"`
}
type appConfiguration struct {
	Presets            []appPreset
	Classifiers        map[string]classifierSpec
	Badges             map[string]badgeSpec
	Files              []string
	RuleOrigins        map[string]string
	KnownNamespaces    map[string]bool
	DisabledLocalRules map[string][]appPreset
	FileDescriptions   map[string]ruleDescription
}

func decodeConfig(data []byte, base string) (configDocument, []appPreset, error) {
	var document configDocument
	var decoded any
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&decoded); err != nil {
		return document, nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return document, nil, fmt.Errorf("%s", tr("配置必须只有一个 YAML/JSON 文档"))
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return document, nil, err
	}
	if _, legacy := decoded.([]any); legacy {
		presets, err := loadAppPresets(encoded)
		for i := range presets {
			presets[i].Hooks.setBase(base)
		}
		return document, presets, err
	}
	jsonDecoder := json.NewDecoder(bytes.NewReader(encoded))
	jsonDecoder.DisallowUnknownFields()
	if err := jsonDecoder.Decode(&document); err != nil {
		return document, nil, err
	}
	if document.Version != 1 {
		return document, nil, fmt.Errorf("%s", tr("配置需要 version: 1"))
	}
	var ids []string
	for id := range document.Rules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var presets []appPreset
	for _, id := range ids {
		preset := document.Rules[id]
		if preset.ID != "" && preset.ID != id {
			return document, nil, fmt.Errorf(tr("规则键 %s 与 id 不一致"), id)
		}
		preset.ID = id
		if preset.Name == "" {
			preset.Name = id
		}
		if preset.recursive() {
			if err := normalizeRecursiveRule(&preset, base); err != nil {
				return document, nil, fmt.Errorf("rule %s: %w", id, err)
			}
			presets = append(presets, preset)
			continue
		}
		for index := range preset.Sources {
			source := &preset.Sources[index]
			if _, err := parseRootPrune(source.Roots.Prune); err != nil {
				return document, nil, err
			}
			if source.Roots.Mode == "" {
				source.Roots.Mode = "inherit"
				if len(source.Roots.Paths) > 0 || source.Roots.Resolver != nil {
					source.Roots.Mode = "replace"
				}
			}
			switch source.Roots.Mode {
			case "inherit":
				if len(source.Roots.Paths) > 0 || source.Roots.Resolver != nil {
					return document, nil, fmt.Errorf(tr("规则 %s：inherit 不接受 paths 或 resolver"), id)
				}
			case "replace", "append":
				if len(source.Roots.Paths) == 0 && source.Roots.Resolver == nil {
					return document, nil, fmt.Errorf(tr("规则 %s：%s 需要 paths 或 resolver"), id, source.Roots.Mode)
				}
			default:
				return document, nil, fmt.Errorf(tr("规则 %s：未知根模式 %s"), id, source.Roots.Mode)
			}
			if resolver := source.Roots.Resolver; resolver != nil {
				resolver.base = base
				if err := resolver.validate(); err != nil {
					return document, nil, fmt.Errorf(tr("规则 %s：%w"), id, err)
				}
			}
			for pathIndex, path := range source.Roots.Paths {
				if strings.TrimSpace(path) == "" {
					return document, nil, fmt.Errorf(tr("规则 %s：根路径不能为空"), id)
				}
				if source.Roots.Resolver != nil {
					clean := filepath.Clean(path)
					if filepath.IsAbs(path) || strings.HasPrefix(path, "~") || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
						return document, nil, fmt.Errorf(tr("规则 %s：resolver paths 必须位于返回的根目录内"), id)
					}
				} else if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") && path != "~" {
					path = filepath.Join(escapeGlobPath(base), path)
				}
				if _, err := filepath.Match(path, ""); err != nil {
					return document, nil, fmt.Errorf(tr("规则 %s：%w"), id, err)
				}
				source.Roots.Paths[pathIndex] = path
			}
		}
		presets = append(presets, preset)
	}
	if len(presets) > 0 {
		encoded, err := json.Marshal(presets)
		if err != nil {
			return document, nil, err
		}
		presets, err = loadAppPresets(encoded)
		if err != nil {
			return document, nil, err
		}
		// The JSON round trip validates legacy rules; retain each resolver's
		// configuration directory, which is runtime state rather than config.
		for i := range presets {
			if presets[i].recursive() {
				if err := normalizeRecursiveRule(&presets[i], base); err != nil {
					return document, nil, err
				}
			}
			presets[i].Hooks.setBase(base)
			for j := range presets[i].Sources {
				if resolver := presets[i].Sources[j].Roots.Resolver; resolver != nil {
					resolver.base = base
				}
			}
		}
	}
	for id, classifier := range document.Classifiers {
		if classifier.Resolver != nil {
			classifier.Resolver.base = base
			if err := classifier.Resolver.validate(); err != nil {
				return document, nil, fmt.Errorf(tr("识别器 %s：%w"), id, err)
			}
		}
	}
	return document, presets, nil
}
func defaultRuleFiles(home string) []string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		base = filepath.Join(home, ".config")
	}
	var paths []string
	for _, name := range []string{"rules.yaml", "rules.yml", "rules.json"} {
		path := filepath.Join(base, "findo", name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			paths = append(paths, path)
			break
		}
	}
	directory := filepath.Join(base, "findo", "rules.d")
	entries, _ := os.ReadDir(directory)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		extension := strings.ToLower(filepath.Ext(entry.Name()))
		if extension != ".yaml" && extension != ".yml" && extension != ".json" {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			paths = append(paths, path)
		}
	}
	return paths
}
func loadConfiguration(paths []string) (appConfiguration, error) {
	store, err := newRulePackStore()
	if err != nil {
		return appConfiguration{}, err
	}
	registry, err := store.readRegistry()
	if err != nil {
		return appConfiguration{}, err
	}
	return loadConfigurationWithPacks(paths, store, registry)
}

func loadConfigurationWithPacks(paths []string, store rulePackStore, registry rulePackRegistry) (appConfiguration, error) {
	return loadConfigurationWithPackConsent(paths, store, registry, true)
}

func loadConfigurationWithPackConsent(paths []string, store rulePackStore, registry rulePackRegistry, requireResolverConsent bool) (appConfiguration, error) {
	presets, err := loadAppPresets(builtinAppPresets)
	if err != nil {
		return appConfiguration{}, err
	}
	localizeBuiltinPresets(presets)
	classifiers, badges := builtinPresentation()
	result := appConfiguration{Presets: presets, Classifiers: classifiers, Badges: badges, RuleOrigins: map[string]string{}, KnownNamespaces: map[string]bool{"core": true}, DisabledLocalRules: map[string][]appPreset{}, FileDescriptions: map[string]ruleDescription{}}
	for _, preset := range presets {
		result.RuleOrigins[preset.ID] = "core"
	}
	for _, source := range registry.Sources {
		result.KnownNamespaces[source.ID] = true
	}
	installed, err := store.orderedPacks(registry)
	if err != nil {
		return result, err
	}
	packLoader := newRulePackConfigurationLoader(&result, registry, installed, requireResolverConsent)
	if err := packLoader.loadRoots(installed); err != nil {
		return result, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return result, err
	}
	paths = append(defaultRuleFiles(home), paths...)
	states := map[string]bool{}
	visiting := map[string]bool{}
	disabledFiles := map[string]bool{}
	var loadLocal func(string, int, *ruleExtension, string) error
	loadLocal = func(path string, depth int, extension *ruleExtension, currentNamespace string) error {
		if depth > 16 {
			return fmt.Errorf("local rule inheritance exceeds 16 levels")
		}
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return err
		}
		identity, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		if visiting[identity] {
			return fmt.Errorf("local rule inheritance cycle: %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hookDigest := fmt.Sprintf("%x", sha256.Sum256(data))
		var header map[string]any
		_ = yaml.Unmarshal(data, &header)
		var inherited []ruleExtension
		var packageDescription ruleDescription
		if _, isPack := header["schema_version"]; isPack {
			pack, err := decodeRulePack(data)
			if err != nil {
				return err
			}
			data = pack.Config
			inherited = pack.Extends
			packageDescription = pack.Description
			header["namespace"] = pack.ID
		}
		document, extra, err := decodeConfig(data, filepath.Dir(path))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		result.FileDescriptions[path] = document.Description
		if len(document.Description) == 0 {
			result.FileDescriptions[path] = packageDescription
		}
		if _, isPack := header["schema_version"]; isPack {
			document.Namespace = header["namespace"].(string)
		}
		if document.Namespace == "" && filepath.Clean(filepath.Dir(path)) == filepath.Join(filepath.Dir(store.root), "rules.d") {
			document.Namespace = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		originalNamespace := document.Namespace
		namespace := originalNamespace
		if extension != nil {
			namespace = extension.targetNamespace(currentNamespace, originalNamespace)
		}
		for _, candidate := range []string{originalNamespace, namespace} {
			if candidate != "" {
				if !validPresetName(candidate) || candidate == "core" {
					return fmt.Errorf("invalid local rule namespace")
				}
				result.KnownNamespaces[candidate] = true
			}
		}
		key := identity + "\x00" + namespace
		if states[key] {
			if depth > 0 && disabledFiles[key] {
				return fmt.Errorf("inherited local namespace is disabled: %s", path)
			}
			return nil
		}
		visiting[identity] = true
		defer delete(visiting, identity)
		if registry.disabled(originalNamespace) || registry.disabled(namespace) {
			if depth > 0 {
				return fmt.Errorf("inherited namespace %s is disabled", namespace)
			}
			if err := remapConfigurationNamespace(&document, extra, originalNamespace, namespace); err != nil {
				return err
			}
			_, preview := namespaceConfiguration(document, extra, namespace)
			result.DisabledLocalRules[path] = preview
			disabledFiles[key], states[key] = true, true
			return nil
		}
		inherited = append(inherited, document.Extends...)
		for _, parent := range inherited {
			parentPath, err := parent.resolvePath(path)
			if err != nil {
				return err
			}
			if parentPath != "" {
				if _, err := os.Stat(parentPath); err == nil {
					if err := loadLocal(parentPath, depth+1, &parent, namespace); err != nil {
						return err
					}
					continue
				} else if !os.IsNotExist(err) || parent.remoteURL() == "" {
					return err
				}
			}
			parentURL := parent.remoteURL()
			for _, source := range registry.Sources {
				if (source.URL == parentURL || source.UpdateURL == parentURL) && registry.disabled(source.ID) {
					return fmt.Errorf("inherited namespace %s is disabled", source.ID)
				}
			}
			entry, found := packLoader.byURL[parentURL]
			if !found {
				return fmt.Errorf("inherited URL is not installed; run findo rule add %s", parentURL)
			}
			if err := packLoader.load(entry, parent.targetNamespace(namespace, entry.pack.ID)); err != nil {
				return err
			}
		}

		if err := remapConfigurationNamespace(&document, extra, originalNamespace, namespace); err != nil {
			return err
		}
		if namespace != "" {
			document, extra = namespaceConfiguration(document, extra, namespace)
		}
		bindRuleHookOrigins(extra, ruleHookOrigin{Path: path, SHA256: hookDigest, Namespace: namespace})
		if err := result.mergeDocument(document, extra, path); err != nil {
			return err
		}
		if !containsString(result.Files, path) {
			result.Files = append(result.Files, path)
		}
		states[key] = true
		return nil
	}
	for _, path := range paths {
		if err := loadLocal(path, 0, nil, ""); err != nil {
			return result, err
		}
	}
	if err := expandRecursiveConfiguration(&result); err != nil {
		return result, err
	}
	return result, nil
}

func (result *appConfiguration) mergeDocument(document configDocument, extra []appPreset, origin string) error {
	for _, preset := range extra {
		result.RuleOrigins[preset.ID] = origin
		existing := -1
		for index, original := range result.Presets {
			if original.ID == preset.ID {
				existing = index
				break
			}
		}
		if existing >= 0 {
			if !preset.Override {
				return fmt.Errorf(tr("规则 %s 已存在；显式 override: true 才能替换"), preset.ID)
			}
			result.Presets[existing] = preset
		} else {
			if preset.Override {
				return fmt.Errorf(tr("规则 %s 不存在，无法 override"), preset.ID)
			}
			result.Presets = append(result.Presets, preset)
		}
	}
	for id, classifier := range document.Classifiers {
		classifier.user = true
		if original, ok := result.Classifiers[id]; ok {
			classifier = mergeClassifier(original, classifier)
		}
		result.Classifiers[id] = classifier
	}
	for id, badge := range document.Badges {
		if original, ok := result.Badges[id]; ok {
			if badge.Icon == "" {
				badge.Icon = original.Icon
			}
			if badge.Label == "" {
				badge.Label = original.Label
			}
			if badge.Tip == "" {
				badge.Tip = original.Tip
			}
		}
		result.Badges[id] = badge
	}
	return nil
}
func mergeClassifier(original, override classifierSpec) classifierSpec {
	result := override
	if result.Namespace == "" {
		result.Namespace = original.Namespace
	}
	if result.Labels == nil {
		result.Labels = original.Labels
	}
	if result.When == "" {
		result.When = original.When
	}
	if result.Category == "" {
		result.Category = original.Category
	}
	if result.Priority == nil {
		result.Priority = original.Priority
	}
	if result.Project == nil {
		result.Project = original.Project
	}
	if result.Resolver == nil {
		result.Resolver = original.Resolver
	}
	old, next := original.Display, &result.Display
	localized := map[string]ruleDescription{}
	for key, overrideValue := range map[string]*string{"name": next.Name, "fallback": next.Fallback, "secondary": next.Secondary, "tip": next.Tip} {
		source := next.translations
		if overrideValue == nil {
			source = old.translations
		}
		if text, ok := source[key]; ok {
			localized[key] = text
		}
	}
	next.translations = localized
	if next.Icon == nil {
		next.Icon = old.Icon
	}
	if next.Badges == nil {
		next.Badges = old.Badges
	}
	if next.Name == nil {
		next.Name = old.Name
	}
	if next.Fallback == nil {
		next.Fallback = old.Fallback
	}
	if next.Secondary == nil {
		next.Secondary = old.Secondary
	}
	if next.Tip == nil {
		next.Tip = old.Tip
	}
	return result
}
