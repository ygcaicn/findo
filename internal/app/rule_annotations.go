package app

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type compiledAnnotation struct {
	binding *ruleBinding
	key     string
	roots   []scanTarget
	baseKey string
}
type ruleAnnotations struct {
	inventory   *indexInventory
	files       []compiledAnnotation
	directories []compiledAnnotation
	catalog     *ruleCatalog
	input       []scanTarget
	bindings    []*ruleBinding
	roots       map[string][]scanTarget
	contexts    map[string][]*searchNode
}

func newRuleAnnotations(catalog *ruleCatalog, input []scanTarget, plan *queryPlan) (*ruleAnnotations, error) {
	result := &ruleAnnotations{catalog: catalog, input: input, roots: map[string][]scanTarget{}, contexts: map[string][]*searchNode{}}
	var variants []*ruleBinding
	referenced := map[string]bool{}
	for _, preset := range catalog.presets {
		variants = append(variants, catalog.bindings[preset.ID]...)
	}
	variants = append(variants, catalog.sourceBindings...)
	for name, node := range catalog.sourceMatchers {
		result.contexts[name] = append(result.contexts[name], node)
	}
	if plan != nil {
		for _, branch := range plan.branches {
			bindings := allBindings(branch)
			variants = append(variants, bindings...)
			for _, binding := range bindings {
				referenced[binding.context.key()] = true
			}
		}
		for name, nodes := range plan.contexts {
			result.contexts[name] = append(result.contexts[name], nodes...)
		}
	}
	// A generic directory query still recognizes project resources in each
	// effective source context, even when it did not select a project rule.
	contexts := map[string]*rootContext{}
	for _, binding := range variants {
		contexts[binding.context.key()] = binding.context
	}
	for _, bindings := range catalog.bindings {
		for _, original := range bindings {
			if original.rule.Scope != "project" {
				continue
			}
			for _, scope := range contexts {
				clone := *original
				clone.context = scope
				variants = append(variants, &clone)
			}
		}
	}
	seen := map[string]bool{}
	rootCache := map[string][]scanTarget{}
	resolution := newRootResolution(context.Background())
	if plan != nil && plan.resolution != nil {
		resolution = plan.resolution
	}
	for _, binding := range variants {
		key := binding.key()
		if seen[key] {
			continue
		}
		seen[key] = true
		result.bindings = append(result.bindings, binding)
		if !binding.guard && binding.rule.Scope == "" {
			continue
		}
		contextKey := binding.context.key()
		roots, ok := rootCache[contextKey]
		if !ok {
			// Annotation must not execute programs from unrelated rules.
			if binding.context.dynamic() {
				if _, active := resolution.targets[contextKey]; !active && !referenced[contextKey] {
					continue
				}
			}
			var err error
			roots, err = binding.context.resolve(input, catalog.home, resolution)
			if err != nil {
				return nil, err
			}
			rootCache[contextKey] = roots
		}
		result.roots[key] = roots
	}
	for _, binding := range result.bindings {
		compiled := compiledAnnotation{binding: binding, key: binding.key(), roots: result.roots[binding.key()]}
		if binding.context != nil && binding.rule.Scope == "project" {
			base := *binding
			base.context = nil
			compiled.baseKey = base.key()
		}
		if binding.guard {
			if binding.guardKind == "directory" {
				result.directories = append(result.directories, compiled)
			} else {
				result.files = append(result.files, compiled)
			}
		} else if binding.rule.Entry == "directory" {
			result.directories = append(result.directories, compiled)
		} else if binding.rule.Scope == "roots" && !containsString(binding.rule.Paths, ".") {
			result.files = append(result.files, compiled)
		}
	}
	return result, nil
}
func (annotations *ruleAnnotations) apply(file *fileEntry, now time.Time) {
	if file.ruleKnown != 0 {
		file.foldedPath = ""
		file.foldedName = ""
	}
	file.ruleKnown, file.ruleMatched = 0, 0
	file.ruleKeys = nil
	if file.foldedPath == "" {
		file.foldedPath = strings.ToLower(file.path)
	}
	if file.foldedName == "" {
		file.foldedName = strings.ToLower(file.name)
	}
	bindings := annotations.files
	if file.isDirectory() {
		bindings = annotations.directories
	}
	for _, compiled := range bindings {
		binding, key, roots := compiled.binding, compiled.key, compiled.roots
		if binding.guard {
			if !guardTypeMatches(binding, *file) {
				continue
			}
			for _, root := range roots {
				if !root.prunesPath(file.path) && ((!binding.rootsOnly && pathWithinDirectory(file.path, root.root)) || (binding.rootsOnly && file.path == root.root)) {
					file.ruleKeys = append(file.ruleKeys, key)
					break
				}
			}
			continue
		}
		rule := binding.rule
		if rule.Scope == "roots" && !file.isDirectory() {
			if containsString(rule.Paths, ".") {
				continue
			}
			if len(bindingInputRoots(binding, roots, file.path)) > 0 {
				file.ruleKeys = append(file.ruleKeys, key)
			}
			continue
		}
		if rule.Entry != "directory" || !file.isDirectory() {
			continue
		}
		matched := false
		if rule.Scope == "project" {
			for _, root := range bindingInputRoots(binding, roots, file.path) {
				target := scanTarget{root: root.root, rule: rule}
				if !matchesDirectoryName(rule.DirectoryNames, file.name) ||
					ruleExcludesDirectory(target, file.path, false) ||
					(len(rule.DirectoryMarkers) > 0 && !annotations.hasMarker(file.path, rule.DirectoryMarkers, true)) ||
					(rule.RequireMarkers && !annotations.hasMarker(filepath.Dir(file.path), rule.ProjectMarkers, false)) {
					continue
				}
				matched = true
				break
			}
		} else {
			for _, matcher := range binding.paths {
				if matcher.MatchString(file.path) {
					matched = true
					break
				}
			}
		}
		if matched {
			file.ruleKeys = append(file.ruleKeys, key)
			if compiled.baseKey != "" && !containsString(file.ruleKeys, compiled.baseKey) {
				file.ruleKeys = append(file.ruleKeys, compiled.baseKey)
			}
		}
	}
	entry := searchEntry{full: file.path, folded: file.foldedPath, file: *file, now: now, ruleMemo: &ruleMemo{}}
	for name, nodes := range annotations.contexts {
		for _, node := range nodes {
			if node.matches(entry) {
				file.ruleKeys = append(file.ruleKeys, "rule:"+name)
				break
			}
		}
	}
	file.rules = nil
	entry.file = *file
	for _, preset := range annotations.catalog.presets {
		if annotations.catalog.matches(preset.ID, entry) {
			file.rules = append(file.rules, preset.ID)
		}
	}
	file.ruleKnown = entry.ruleMemo.known
	file.ruleMatched = entry.ruleMemo.matched
	sort.Strings(file.rules)
}

func (annotations *ruleAnnotations) hasMarker(path string, patterns []string, regular bool) bool {
	if annotations.inventory != nil {
		return annotations.inventory.hasMarker(path, patterns, regular)
	}
	if regular {
		return hasDirectoryMarker(path, patterns)
	}
	return hasProjectMarker(path, patterns)
}
