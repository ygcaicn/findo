package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type aggregateSpec struct {
	translations ruleDescription
	ID           string `json:"id"`
	Name         string `json:"name,omitempty"`
}
type captureSpec struct {
	From  string `json:"from"`
	Regex string `json:"regex"`
}

type ruleTreeNode struct {
	ID, OwnID string
	Spec      appPreset
	Parent    *ruleTreeNode
	Children  []*ruleTreeNode
	Roots     rootSpec
	OwnsRoots bool
}

func (preset appPreset) recursive() bool {
	return preset.treeDefinition || preset.Children != nil || preset.Roots != nil || preset.Aggregate != nil || preset.Capture != nil || preset.Resolver != nil || preset.Ref != "" || (!emptyDisplay(preset.Display) && len(preset.Rules) == 0 && len(preset.Sources) == 0)
}
func emptyDisplay(display displaySpec) bool {
	return display.Icon == nil && display.Badges == nil && display.Name == nil && display.Fallback == nil && display.Secondary == nil && display.Tip == nil
}
func sortedChildIDs(children map[string]appPreset) []string {
	ids := make([]string, 0, len(children))
	for id := range children {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func flattenedDefinitions(presets []appPreset) []appPreset {
	var result []appPreset
	var visit func(appPreset, string)
	visit = func(spec appPreset, id string) {
		spec.ID = id
		result = append(result, spec)
		for _, local := range sortedChildIDs(spec.Children) {
			visit(spec.Children[local], treeChildID(id, local))
		}
	}
	for _, spec := range presets {
		visit(spec, spec.ID)
	}
	return result
}
func treeChildID(parent, child string) string {
	parts := strings.SplitN(parent, "@", 2)
	id := parts[0] + "." + child
	if len(parts) == 2 {
		id += "@" + parts[1]
	}
	return id
}
func validateRecursiveRule(preset appPreset) error {
	if len(preset.Rules) > 0 || len(preset.Sources) > 0 {
		return fmt.Errorf("recursive rule %s cannot mix legacy rules/sources with roots, children or presentation", preset.ID)
	}
	if preset.Ref != "" && (preset.Roots != nil || preset.Query != "" || len(preset.Children) > 0 || preset.Resolver != nil) {
		return fmt.Errorf("ref rule %s cannot also declare roots, query, resolver or children", preset.ID)
	}
	if preset.Aggregate != nil && strings.TrimSpace(preset.Aggregate.ID) == "" {
		return fmt.Errorf("rule %s needs aggregate.id", preset.ID)
	}
	values := preset.Display.templates()
	if preset.Aggregate != nil {
		values = append(values, &preset.Aggregate.ID, &preset.Aggregate.Name)
		for _, text := range preset.Aggregate.translations {
			values = append(values, textValue(text))
		}
	}
	for _, value := range values {
		if err := validateTreeTemplate(value); err != nil {
			return fmt.Errorf("rule %s: %w", preset.ID, err)
		}
	}
	if preset.Capture != nil {
		switch preset.Capture.From {
		case "root.path", "root.name", "entry.path", "entry.name", "entry.relative_path":
		default:
			return fmt.Errorf("rule %s: unknown capture source %s", preset.ID, preset.Capture.From)
		}
		if _, err := regexp.Compile(preset.Capture.Regex); err != nil {
			return fmt.Errorf("rule %s capture: %w", preset.ID, err)
		}
	}
	if preset.Resolver != nil {
		if err := preset.Resolver.validate(); err != nil {
			return err
		}
	}
	if preset.Resolver != nil && preset.Query == "" {
		return fmt.Errorf("rule %s: a query resolver requires a query", preset.ID)
	}
	for _, id := range sortedChildIDs(preset.Children) {
		if !validPresetName(id) {
			return fmt.Errorf("invalid child rule %q", id)
		}
		child := preset.Children[id]
		if err := child.Hooks.validate(); err != nil {
			return err
		}
		if err := validateRecursiveRule(child); err != nil {
			return err
		}
	}
	return nil
}

func normalizeTreeRoots(spec *rootSpec, base string) error {
	if _, err := parseRootPrune(spec.Prune); err != nil {
		return err
	}
	if spec.Mode == "" {
		spec.Mode = "inherit"
		if len(spec.Paths) > 0 || spec.Resolver != nil {
			spec.Mode = "replace"
		}
	}
	switch spec.Mode {
	case "inherit":
		if len(spec.Paths) > 0 || spec.Resolver != nil {
			return fmt.Errorf("inherit does not accept paths or resolver")
		}
	case "replace", "append":
		if len(spec.Paths) == 0 && spec.Resolver == nil {
			return fmt.Errorf("%s requires paths or resolver", spec.Mode)
		}
	default:
		return fmt.Errorf("unknown roots mode %q", spec.Mode)
	}
	if spec.Resolver != nil {
		spec.Resolver.base = base
		if err := spec.Resolver.validate(); err != nil {
			return err
		}
	}
	for i, path := range spec.Paths {
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("empty root path")
		}
		if spec.Resolver != nil {
			clean := filepath.Clean(path)
			if filepath.IsAbs(path) || strings.HasPrefix(path, "~") || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
				return fmt.Errorf("resolver paths must stay within returned roots")
			}
		} else if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~/") && path != "~" {
			path = filepath.Join(escapeGlobPath(base), path)
		}
		if _, err := filepath.Match(path, ""); err != nil {
			return err
		}
		spec.Paths[i] = path
	}
	return nil
}
func normalizeRecursiveRule(preset *appPreset, base string) error {
	preset.treeDefinition = true
	if preset.Roots != nil {
		if err := normalizeTreeRoots(preset.Roots, base); err != nil {
			return err
		}
	}
	preset.Hooks.setBase(base)
	if preset.Resolver != nil {
		preset.Resolver.base = base
	}
	for _, id := range sortedChildIDs(preset.Children) {
		child := preset.Children[id]
		if child.ID != "" && child.ID != id {
			return fmt.Errorf("child rule key %s disagrees with id", id)
		}
		child.ID = id
		if child.Name == "" {
			child.Name = id
		}
		if err := normalizeRecursiveRule(&child, base); err != nil {
			return err
		}
		preset.Children[id] = child
	}
	return validateRecursiveRule(*preset)
}

// Flatten tree syntax into ordinary named sources and OR queries. Structural
// depth does not become a chain of nested query references.
func expandRecursiveConfiguration(configuration *appConfiguration) error {
	definitions := map[string]appPreset{}
	var register func(appPreset, string)
	register = func(spec appPreset, id string) {
		definitions[id] = spec
		for _, child := range sortedChildIDs(spec.Children) {
			register(spec.Children[child], treeChildID(id, child))
		}
	}
	for _, spec := range configuration.Presets {
		register(spec, spec.ID)
	}
	var result []appPreset
	var nodes []*ruleTreeNode
	var build func(appPreset, string, *ruleTreeNode, rootSpec, map[string]bool) (*ruleTreeNode, error)
	build = func(spec appPreset, id string, parent *ruleTreeNode, inherited rootSpec, refs map[string]bool) (*ruleTreeNode, error) {
		if spec.Ref != "" {
			ref := strings.ToLower(strings.TrimSpace(spec.Ref))
			if strings.HasSuffix(ref, "@core") {
				if _, ok := definitions[strings.TrimSuffix(ref, "@core")]; ok {
					ref = strings.TrimSuffix(ref, "@core")
				}
			}
			if !strings.Contains(ref, "@") && spec.Namespace != "" {
				if _, ok := definitions[ref+"@"+spec.Namespace]; ok {
					ref += "@" + spec.Namespace
				}
			}
			if refs[ref] {
				return nil, fmt.Errorf("recursive ref cycle at %s", ref)
			}
			target, ok := definitions[ref]
			if !ok {
				return nil, fmt.Errorf("rule %s references missing definition %s", id, ref)
			}
			if !target.recursive() {
				target.treeReference = ref
				if !strings.Contains(ref, "@") {
					target.treeReference += "@core"
				}
			}
			target.Aliases = spec.Aliases
			next := make(map[string]bool, len(refs)+1)
			for k, v := range refs {
				next[k] = v
			}
			next[ref] = true
			if spec.Aggregate != nil {
				target.Aggregate = spec.Aggregate
			}
			if !emptyDisplay(spec.Display) {
				target.Display = spec.Display
			}
			if spec.Priority != nil {
				target.Priority = spec.Priority
			}
			if spec.Category != "" {
				target.Category = spec.Category
			}
			if spec.Labels != nil {
				target.Labels = spec.Labels
			}

			if !spec.Hooks.empty() {
				target.Hooks = spec.Hooks
				target.hookOrigin = spec.hookOrigin
			}
			return build(target, id, parent, inherited, next)
		}
		roots := inherited
		owns := spec.Roots != nil && spec.Roots.Mode != "inherit"
		if owns {
			roots = *spec.Roots
			if roots.Mode == "append" {
				copy := inherited
				roots.parent = &copy
			}
		}
		if spec.Roots != nil && spec.Roots.Mode == "inherit" && spec.Roots.Prune != "" {
			roots.Prune = spec.Roots.Prune
		}
		node := &ruleTreeNode{ID: id, Spec: spec, Parent: parent, Roots: roots, OwnsRoots: owns}
		nodes = append(nodes, node)
		var alternatives []string
		if strings.TrimSpace(spec.Query) != "" || spec.treeReference != "" || !spec.recursive() {
			digest := sha256.Sum256([]byte(id))
			node.OwnID = fmt.Sprintf("treeown%x", digest[:12])
			if spec.Namespace != "" {
				node.OwnID += "@" + spec.Namespace
			}
			own := appPreset{ID: node.OwnID, Name: spec.Name, Namespace: spec.Namespace, treeNode: node, treeOwn: true}
			if spec.treeReference != "" {
				selection := selectExpression("rule:" + spec.treeReference)
				own.Sources = []sourceSpec{{Roots: roots, Select: sourceSelection{Files: selection, Directories: selection}}}
			} else if spec.recursive() {
				selection := selectExpression(spec.Query)
				own.Sources = []sourceSpec{{Roots: roots, Select: sourceSelection{Files: selection, Directories: selection}}}
			} else {
				own.Rules = spec.Rules
				own.Sources = spec.Sources
				own.Query = spec.Query
			}
			result = append(result, own)
			alternatives = append(alternatives, "rule:"+node.OwnID)
		}
		for _, local := range sortedChildIDs(spec.Children) {
			childSpec := spec.Children[local]
			childSpec.Namespace = spec.Namespace
			child, err := build(childSpec, treeChildID(id, local), node, roots, refs)
			if err != nil {
				return nil, err
			}
			node.Children = append(node.Children, child)
		}
		// Reference own sources directly instead of chaining parent/child
		// queries, so deep navigation does not hit the query recursion limit.
		var collect func(*ruleTreeNode)
		collect = func(child *ruleTreeNode) {
			if child.OwnID != "" {
				alternatives = append(alternatives, "rule:"+child.OwnID)
			}
			for _, next := range child.Children {
				collect(next)
			}
		}
		for _, child := range node.Children {
			collect(child)
		}
		if len(alternatives) == 0 {
			return nil, fmt.Errorf("recursive rule %s has no query in its subtree", id)
		}
		public := appPreset{ID: id, Name: spec.Name, Namespace: spec.Namespace, Description: spec.Description, Aliases: spec.Aliases,
			Query: strings.Join(alternatives, " or "), Hooks: spec.Hooks, hookOrigin: spec.hookOrigin, treeNode: node}
		result = append(result, public)
		return node, nil
	}
	for _, spec := range configuration.Presets {
		if !spec.recursive() {
			result = append(result, spec)
			continue
		}
		if _, err := build(spec, spec.ID, nil, rootSpec{Mode: "inherit"}, map[string]bool{spec.ID: true}); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, preset := range result {
		if seen[preset.ID] {
			return fmt.Errorf("recursive rule id collision: %s", preset.ID)
		}
		seen[preset.ID] = true
	}
	configuration.Presets = result
	for _, node := range nodes {
		top := node
		for top.Parent != nil {
			top = top.Parent
		}
		origin := configuration.RuleOrigins[top.ID]
		if origin == "" {
			origin = node.Spec.hookOrigin.Path
		}
		configuration.RuleOrigins[node.ID] = origin
		if node.OwnID != "" {
			configuration.RuleOrigins[node.OwnID] = origin
		}
	}
	return nil
}

func validateTreeTemplate(value *string) error {
	if value == nil {
		return nil
	}
	for _, match := range displayVariable.FindAllStringSubmatch(*value, -1) {
		field := match[1]
		valid := displayFields[field] || field == "root.path" || field == "root.name" || field == "entry.relative_path"
		for _, prefix := range []string{"capture.", "meta."} {
			valid = valid || (strings.HasPrefix(field, prefix) && metadataField.MatchString(strings.TrimPrefix(field, prefix)))
		}
		if !valid {
			return fmt.Errorf("unknown tree template field {%s}", field)
		}
	}
	if strings.ContainsAny(displayVariable.ReplaceAllString(*value, ""), "{}") {
		return fmt.Errorf("incomplete tree template braces")
	}
	return nil
}

// Identity components are encoded as a tuple before hashing. Display labels,
// separators in IDs and path prefixes cannot cause a group-key collision.
func aggregateIdentity(parent, node, source, local string) string {
	data, _ := json.Marshal([]string{parent, node, source, local})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func decodeTreeConfigForHooks(data []byte, base, namespace, id string) (ruleHooks, error) {
	document, presets, err := decodeConfig(data, base)
	if err != nil {
		return ruleHooks{}, err
	}
	if namespace != "" {
		_, presets = namespaceConfiguration(document, presets, namespace)
	}
	var find func(appPreset, string) (ruleHooks, bool)
	find = func(spec appPreset, key string) (ruleHooks, bool) {
		if key == id {
			return spec.Hooks, true
		}
		for _, child := range sortedChildIDs(spec.Children) {
			if hooks, ok := find(spec.Children[child], treeChildID(key, child)); ok {
				return hooks, true
			}
		}
		return ruleHooks{}, false
	}
	for _, spec := range presets {
		if hooks, ok := find(spec, spec.ID); ok {
			return hooks, nil
		}
	}
	return ruleHooks{}, fmt.Errorf("hook rule %s is missing from original snapshot", id)
}
