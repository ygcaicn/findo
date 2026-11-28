package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type ruleBinding struct {
	treeNode      string
	include       extensionMatcher
	exclude       extensionMatcher
	compiledTypes bool
	context       *rootContext
	guard         bool
	guardKind     string
	rootsOnly     bool
	guardID       string
	parentGuards  []string
	skipRoot      bool
	id            string
	title         string
	index         int
	rule          appRule
	paths         []*regexp.Regexp
}

func (binding *ruleBinding) key() string {
	if binding.guard {
		return binding.guardID
	}
	key := fmt.Sprintf("%s#%d", binding.id, binding.index)
	if binding.context != nil {
		key += "@" + binding.context.key()
	}
	return key
}

type ruleCatalog struct {
	treeNodes       map[string]*ruleTreeNode
	treeOwn         map[string]*ruleTreeNode
	dependencyDepth map[string]int
	namespace       string
	ambiguous       map[string][]string
	labelDependent  map[string]bool
	labelMask       uint64
	ruleIndex       map[string]int
	staticMask      uint64
	sources         map[string][]sourceProgram
	sourceMatchers  map[string]*searchNode
	sourceBindings  []*ruleBinding
	presets         []appPreset
	names           map[string]string
	queries         map[string]listSearch
	bindings        map[string][]*ruleBinding
	home            string
}

var defaultRules struct {
	sync.Once
	catalog *ruleCatalog
	err     error
}

func builtinRuleCatalog() (*ruleCatalog, error) {
	defaultRules.Do(func() {
		presets, err := loadAppPresets(builtinAppPresets)
		if err != nil {
			defaultRules.err = err
			return
		}
		localizeBuiltinPresets(presets)
		defaultRules.catalog, defaultRules.err = newRuleCatalog(presets)
	})
	return defaultRules.catalog, defaultRules.err
}

func (catalog *ruleCatalog) canonical(name string) string {
	if catalog == nil {
		return ""
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if !strings.Contains(name, "@") && catalog.namespace != "" {
		if scoped := catalog.names[name+"@"+catalog.namespace]; scoped != "" {
			return scoped
		}
	}
	return catalog.names[name]
}
func newRuleCatalog(presets []appPreset) (*ruleCatalog, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	catalog := &ruleCatalog{ambiguous: map[string][]string{}, labelDependent: map[string]bool{}, ruleIndex: map[string]int{}, sources: map[string][]sourceProgram{}, sourceMatchers: map[string]*searchNode{}, presets: presets, home: home, names: map[string]string{}, queries: map[string]listSearch{}, bindings: map[string][]*ruleBinding{}}
	catalog.treeNodes, catalog.treeOwn = map[string]*ruleTreeNode{}, map[string]*ruleTreeNode{}
	for _, preset := range presets {
		if preset.treeNode != nil {
			if preset.treeOwn {
				catalog.treeOwn[preset.ID] = preset.treeNode
			} else {
				catalog.treeNodes[preset.ID] = preset.treeNode
			}
		}
	}
	// Qualified names always resolve; short names resolve only when unique.
	candidates := map[string][]string{}
	for _, preset := range presets {
		for _, name := range append([]string{preset.ID}, preset.Aliases...) {
			qualified := name
			if !strings.Contains(name, "@") {
				qualified += "@core"
			}
			if catalog.names[qualified] != "" {
				return nil, fmt.Errorf(tr("重复规则或别名：%s"), qualified)
			}
			catalog.names[qualified] = preset.ID
			short := strings.Split(name, "@")[0]
			candidates[short] = append(candidates[short], qualified)
		}
	}
	// Keep qualified references written for 0.10.0 working after the groups
	// move to the official pack, without creating ambiguous short names.
	for _, legacy := range []string{"dev-cache", "dev-dependencies"} {
		if catalog.names[legacy+"@core"] == "" && catalog.names[legacy+"@official"] != "" {
			catalog.names[legacy+"@core"] = catalog.names[legacy+"@official"]
		}
	}
	for short, choices := range candidates {
		if len(choices) == 1 {
			catalog.names[short] = catalog.names[choices[0]]
		} else {
			sort.Strings(choices)
			catalog.ambiguous[short] = choices
		}
	}
	for _, preset := range presets {
		catalog.ruleIndex[preset.ID] = len(catalog.ruleIndex)
		for index, rule := range preset.Rules {
			binding := &ruleBinding{id: preset.ID, title: preset.Name, index: index, rule: rule, include: compileExtensionMatcher(rule.filter.include, true), exclude: compileExtensionMatcher(rule.filter.exclude, false), compiledTypes: true}
			if rule.Scope != "project" && rule.Scope != "roots" {
				for _, pattern := range rule.Paths {
					if strings.HasPrefix(pattern, "~/") {
						pattern = filepath.Join(escapeGlobPath(home), strings.TrimPrefix(pattern, "~/"))
					}
					if rule.Entry != "directory" {
						pattern = strings.TrimRight(pattern, "/") + "/*"
					}
					matcher, err := compileListGlob(pattern)
					if err != nil {
						return nil, err
					}
					binding.paths = append(binding.paths, matcher)
				}
			}
			catalog.bindings[preset.ID] = append(catalog.bindings[preset.ID], binding)
		}
	}
	for _, preset := range presets {
		if preset.Query == "" {
			continue
		}
		query, err := parseSearchWithRules(preset.Query, catalog.inNamespace(presetNamespace(preset)), true)
		if err != nil {
			return nil, fmt.Errorf(tr("规则 %s：%w"), preset.ID, err)
		}
		if query.node == nil {
			return nil, fmt.Errorf(tr("规则 %s 的 query 不能为空"), preset.ID)
		}
		catalog.queries[preset.ID] = query
	}
	for _, preset := range presets {
		for index, source := range preset.Sources {
			enabled := false
			for _, selection := range []struct {
				kind  string
				value selectExpression
			}{{"file", source.Select.Files}, {"directory", source.Select.Directories}} {
				if selection.value == "" {
					continue
				}
				enabled = true
				query := listSearch{}
				if selection.value != selectAll {
					var err error
					query, err = parseSearchWithRules(string(selection.value), catalog.inNamespace(presetNamespace(preset)), true)
					if err != nil {
						return nil, fmt.Errorf(tr("规则 %s source %d：%w"), preset.ID, index+1, err)
					}
					if query.node == nil {
						return nil, fmt.Errorf(tr("规则 %s 的选择条件不能为空"), preset.ID)
					}
					if preset.treeOwn {
						bindTreeQueryReferences(query.node, catalog)
					}
				}
				catalog.sources[preset.ID] = append(catalog.sources[preset.ID], sourceProgram{index: index, kind: selection.kind, roots: source.Roots, query: query})
			}
			if !enabled {
				return nil, fmt.Errorf(tr("规则 %s 的 source 需要选择 files 或 directories"), preset.ID)
			}
		}
	}
	dependencies := func(name string) []string {
		result := referencedRules(catalog.queries[name].node)
		for _, program := range catalog.sources[name] {
			result = append(result, referencedRules(program.query.node)...)
		}
		return result
	}
	states := map[string]int{}
	depths := map[string]int{}
	var visit func(string, []string) error
	visit = func(name string, chain []string) error {
		if states[name] == 1 {
			return fmt.Errorf(tr("规则循环引用：%s"), strings.Join(append(chain, name), " → "))
		}
		if states[name] == 2 {
			return nil
		}
		if len(chain) >= 64 {
			return fmt.Errorf("%s", tr("规则嵌套超过 64 层"))
		}
		states[name] = 1
		depth := 1
		for _, dependency := range dependencies(name) {
			if err := visit(dependency, append(chain, name)); err != nil {
				return err
			}
			depth = max(depth, 1+depths[dependency])
		}
		if depth > 64 {
			return fmt.Errorf(tr("规则 %s 嵌套超过 64 层"), name)
		}
		depths[name] = depth
		states[name] = 2
		return nil
	}
	for _, preset := range presets {
		if err := visit(preset.ID, nil); err != nil {
			return nil, err
		}
	}
	catalog.dependencyDepth = depths
	labelComputed := map[string]bool{}
	var labelRule func(string) bool
	var labelNode func(*searchNode) bool
	labelNode = func(node *searchNode) bool {
		if node == nil {
			return false
		}
		if node.token.mode == "label" || node.token.mode == "lable" {
			return true
		}
		if node.token.mode == "rule" {
			return labelRule(node.token.value)
		}
		for _, child := range node.children {
			if labelNode(child) {
				return true
			}
		}
		return false
	}
	labelRule = func(name string) bool {
		if labelComputed[name] {
			return catalog.labelDependent[name]
		}
		result := labelNode(catalog.queries[name].node)
		for _, program := range catalog.sources[name] {
			result = result || labelNode(program.query.node)
		}
		labelComputed[name] = true
		if result {
			catalog.labelDependent[name] = true
		}
		return result
	}
	for _, preset := range presets {
		if labelRule(preset.ID) && catalog.ruleIndex[preset.ID] < 64 {
			catalog.labelMask |= uint64(1) << uint(catalog.ruleIndex[preset.ID])
		}
	}
	mutable := map[string]bool{}
	computed := map[string]bool{}
	var dynamic func(string) bool
	var nodeDynamic func(*searchNode) bool
	nodeDynamic = func(node *searchNode) bool {
		if node == nil {
			return false
		}
		switch node.token.mode {
		case "label", "lable", "size", "mtime", "mmin", "atime", "amin", "ctime", "cmin", "btime", "bmin":
			return true
		case "rule":
			return dynamic(node.token.value)
		}
		for _, child := range node.children {
			if nodeDynamic(child) {
				return true
			}
		}
		return false
	}
	dynamic = func(name string) bool {
		if computed[name] {
			return mutable[name]
		}
		result := nodeDynamic(catalog.queries[name].node)
		for _, source := range catalog.sources[name] {
			result = result || nodeDynamic(source.query.node)
		}
		mutable[name] = result
		computed[name] = true
		return result
	}
	for _, preset := range presets {
		if index := catalog.ruleIndex[preset.ID]; index < 64 && !dynamic(preset.ID) {
			catalog.staticMask |= uint64(1) << uint(index)
		}
	}
	var usesSource func(string, map[string]bool) bool
	usesSource = func(name string, seen map[string]bool) bool {
		if len(catalog.sources[name]) > 0 {
			return true
		}
		if seen[name] {
			return false
		}
		seen[name] = true
		for _, dependency := range dependencies(name) {
			if usesSource(dependency, seen) {
				return true
			}
		}
		return false
	}
	for _, preset := range presets {
		if !usesSource(preset.ID, map[string]bool{}) {
			continue
		}
		plan, err := newQueryPlan("rule:"+preset.ID, catalog.inNamespace(presetNamespace(preset)), findQuery{})
		if err != nil {
			return nil, fmt.Errorf(tr("规则 %s：%w"), preset.ID, err)
		}
		catalog.sourceMatchers[preset.ID] = searchGroup(searchOr, plan.branches...)
		for _, branch := range plan.branches {
			catalog.sourceBindings = append(catalog.sourceBindings, allBindings(branch)...)
		}
	}
	return catalog, nil
}

func referencedRules(node *searchNode) []string {
	seen := map[string]bool{}
	var result []string
	var walk func(*searchNode)
	walk = func(node *searchNode) {
		if node == nil {
			return
		}
		if node.token.mode == "rule" && !seen[node.token.value] {
			seen[node.token.value] = true
			result = append(result, node.token.value)
		}
		for _, child := range node.children {
			walk(child)
		}
	}
	walk(node)
	return result
}
func (catalog *ruleCatalog) matches(name string, entry searchEntry) bool {
	if node := catalog.treeOwn[name]; node != nil && entry.file.treeReady {
		return entry.file.hasTreeMatch(node.ID)
	}
	if node := catalog.treeNodes[name]; node != nil && entry.file.treeReady {
		for _, match := range entry.file.treeMatches {
			if match.Node == node.ID || treeRuleDescendant(match.Node, node.ID) {
				return true
			}
		}
		return false
	}
	index, exists := catalog.ruleIndex[name]
	if exists && index < 64 {
		bit := uint64(1) << uint(index)
		if catalog.staticMask&bit != 0 && entry.file.ruleKnown&bit != 0 {
			return entry.file.ruleMatched&bit != 0
		}
	}
	if entry.ruleMemo == nil {
		entry.ruleMemo = &ruleMemo{}
	}
	if !exists {
		index = 64
	}
	if result, ok := entry.ruleMemo.get(index, name); ok {
		return result
	}
	result := false
	if len(catalog.sources[name]) > 0 && containsString(entry.file.ruleKeys, "rule:"+name) {
		result = true
	} else if matcher, ok := catalog.sourceMatchers[name]; ok {
		result = matcher.matches(entry)
	} else if query, ok := catalog.queries[name]; ok {
		result = query.node.matches(entry)
	} else {
		for _, binding := range catalog.bindings[name] {
			if catalog.matchesBinding(binding, entry.file) {
				result = true
				break
			}
		}
	}
	entry.ruleMemo.set(index, name, result)
	return result
}
func containsString(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}
func (catalog *ruleCatalog) matchesBinding(binding *ruleBinding, file fileEntry) bool {
	rule := binding.rule
	if binding.guard {
		if binding.treeNode != "" && file.treeReady && !file.hasTreeMatch(binding.treeNode) {
			return false
		}
		return guardTypeMatches(binding, file) && (binding.skipRoot || containsString(file.ruleKeys, binding.key()))
	}
	if rule.Entry == "directory" {
		return file.isDirectory() && containsString(file.ruleKeys, binding.key())
	}
	if file.isDirectory() {
		return false
	}
	if binding.compiledTypes {
		name := file.foldedName
		if name == "" {
			name = strings.ToLower(file.name)
		}
		if !binding.include.matches(name) || binding.exclude.matches(name) {
			return false
		}
	} else if !rule.filter.matches(file.name) {
		return false
	}
	if rule.Scope == "roots" {
		return containsString(rule.Paths, ".") || containsString(file.ruleKeys, binding.key())
	}
	for _, matcher := range binding.paths {
		if matcher.MatchString(file.path) {
			return true
		}
	}
	return false
}

// Classification is a scan snapshot; the TUI never reads marker files.
func (catalog *ruleCatalog) annotate(file *fileEntry, roots []scanTarget, now time.Time) {
	annotations, err := newRuleAnnotations(catalog, roots, nil)
	if err == nil {
		annotations.apply(file, now)
	}
}

// Match the rule's relative discovery roots against ancestors. This uses path
// matching only; directory markers are read once by annotate during scanning.
func bindingInputRoots(binding *ruleBinding, roots []scanTarget, path string) []scanTarget {
	var result []scanTarget
	for _, root := range roots {
		if !pathWithinDirectory(path, root.root) {
			continue
		}
		for current := path; pathWithinDirectory(current, root.root); current = filepath.Dir(current) {
			for _, pattern := range binding.rule.Paths {
				if matched, _ := filepath.Match(filepath.Join(escapeGlobPath(root.root), pattern), current); matched {
					result = append(result, scanTarget{root: current})
				}
			}
			if current == root.root || filepath.Dir(current) == current {
				break
			}
		}
	}
	return result
}

func presetNamespace(preset appPreset) string {
	if preset.Namespace != "" {
		return preset.Namespace
	}
	return "core"
}
