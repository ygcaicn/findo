package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type rootContext struct {
	parent *rootContext
	spec   rootSpec
	id     string
}

func sourceContext(parent *rootContext, spec rootSpec) *rootContext {
	if spec.parent != nil {
		parent = sourceContext(parent, *spec.parent)
	}
	if (spec.Mode == "" || spec.Mode == "inherit") && spec.Prune == "" {
		return parent
	}
	scope := &rootContext{parent: parent, spec: spec}
	scope.id = scope.key()
	return scope
}
func (scope *rootContext) key() string {
	if scope == nil {
		return "input"
	}
	if scope.id != "" {
		return scope.id
	}
	encoded, _ := json.Marshal(scope.spec)
	base := ""
	if scope.spec.Resolver != nil {
		base = scope.spec.Resolver.base
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(scope.parent.key()+"\x00"+string(encoded)+"\x00"+base)))[:16]
}
func (scope *rootContext) needsInput() bool {
	return scope == nil || scope.spec.Mode != "replace" && scope.parent.needsInput()
}

type rootResolution struct {
	ctx     context.Context
	targets map[string][]scanTarget
	skips   []error
}

func newRootResolution(ctx context.Context) *rootResolution {
	return &rootResolution{ctx: ctx, targets: map[string][]scanTarget{}}
}

func (scope *rootContext) dynamic() bool {
	return scope != nil && (scope.spec.Resolver != nil || scope.spec.Mode != "replace" && scope.parent.dynamic())
}

func (scope *rootContext) resolve(input []scanTarget, home string, session *rootResolution) ([]scanTarget, error) {
	if scope == nil {
		return input, nil
	}
	key := scope.key()
	if targets, ok := session.targets[key]; ok {
		return targets, nil
	}
	var result []scanTarget
	if scope.spec.Mode == "append" || scope.spec.Mode == "inherit" || scope.spec.Mode == "" {
		inherited, err := scope.parent.resolve(input, home, session)
		if err != nil {
			return nil, err
		}
		result = append(result, inherited...)
	}
	patterns := scope.spec.Paths
	if resolver := scope.spec.Resolver; resolver != nil {
		request := resolverRequest{Operation: "roots", Home: home}
		for _, root := range input {
			request.Roots = append(request.Roots, root.root)
		}
		response, err := resolver.run(session.ctx, request)
		if err != nil {
			return nil, err
		}
		patterns = nil
		suffixes := scope.spec.Paths
		if len(suffixes) == 0 {
			suffixes = []string{"."}
		}
		for _, path := range response.Paths {
			for _, suffix := range suffixes {
				patterns = append(patterns, filepath.Join(escapeGlobPath(filepath.Clean(path)), suffix))
			}
		}
	}
	for _, pattern := range patterns {
		if pattern == "~" {
			pattern = escapeGlobPath(home)
		} else if strings.HasPrefix(pattern, "~/") {
			pattern = filepath.Join(escapeGlobPath(home), strings.TrimPrefix(pattern, "~/"))
		}
		paths, err := filepath.Glob(pattern)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			root, err := filepath.EvalSymlinks(path)
			if os.IsNotExist(err) {
				continue
			}
			if scope.spec.Resolver != nil && os.IsPermission(err) {
				session.skips = append(session.skips, err)
				continue
			}
			if err != nil {
				return nil, err
			}
			info, err := os.Stat(root)
			if os.IsNotExist(err) {
				continue
			}
			if scope.spec.Resolver != nil && os.IsPermission(err) {
				session.skips = append(session.skips, err)
				continue
			}
			if err != nil {
				return nil, err
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				continue
			}
			result = append(result, scanTarget{root: root, findRoot: path})
		}
	}
	prune, err := parseRootPrune(scope.spec.Prune)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var unique []scanTarget
	for _, target := range result {
		if scope.spec.Prune != "" {
			target.prune, target.pruneExpression = prune, scope.spec.Prune
		}
		key := target.root + "\x00" + target.findRoot + "\x00" + target.pruneExpression
		if !seen[key] {
			seen[key] = true
			unique = append(unique, target)
		}
	}
	session.targets[key] = unique
	return unique, nil
}

type sourceProgram struct {
	index int
	kind  string
	roots rootSpec
	query listSearch
}

func (catalog *ruleCatalog) expandSource(name string, scope *rootContext, parents []string, expand func(*searchNode, *rootContext, []string) (*searchNode, error)) (*searchNode, error) {
	var alternatives []*searchNode
	for _, program := range catalog.sources[name] {
		context := sourceContext(scope, program.roots)
		hash := sha256.Sum256([]byte(name + fmt.Sprint(program.index) + program.kind + context.key() + strings.Join(parents, "/")))
		id := fmt.Sprintf("source:%s:%x", name, hash[:8])
		binding := &ruleBinding{id: name, index: program.index, context: context, guard: true, guardKind: program.kind, rootsOnly: program.kind == "directory" && program.query.node == nil, guardID: id, parentGuards: append([]string(nil), parents...), rule: appRule{Scope: "roots", Paths: []string{"."}}}
		if node := catalog.treeOwn[name]; node != nil {
			binding.treeNode = node.ID
		}
		guard := &searchNode{kind: searchTerm, token: searchToken{kind: searchTerm, mode: "rule", value: name}, binding: binding}
		guard.match = func(entry searchEntry) bool { return catalog.matchesBinding(binding, entry.file) }
		child, err := expand(markSourceTypes(program.query.node), context, append(append([]string(nil), parents...), id))
		if err != nil {
			return nil, err
		}
		if child == nil {
			alternatives = append(alternatives, guard)
		} else {
			alternatives = append(alternatives, searchGroup(searchOpen, guard, child))
		}
	}
	return searchGroup(searchOr, alternatives...), nil
}
func guardTypeMatches(binding *ruleBinding, file fileEntry) bool {
	return (binding.guardKind == "directory") == file.isDirectory()
}
func shadowSourceGuards(node *searchNode) *searchNode {
	bindings := positiveBindings(node)
	shadowed := map[string]bool{}
	for _, binding := range bindings {
		if binding.guard || binding.rule.Scope != "roots" {
			for _, parent := range binding.parentGuards {
				shadowed[parent] = true
			}
		}
	}
	var copyTree func(*searchNode) *searchNode
	copyTree = func(node *searchNode) *searchNode {
		if node == nil {
			return nil
		}
		copy := *node
		copy.children = nil
		for _, child := range node.children {
			copy.children = append(copy.children, copyTree(child))
		}
		if node.binding != nil && node.binding.guard && shadowed[node.binding.guardID] {
			binding := *node.binding
			binding.skipRoot = true
			copy.binding = &binding
			copy.match = func(entry searchEntry) bool {
				if binding.treeNode != "" && entry.file.treeReady && !entry.file.hasTreeMatch(binding.treeNode) {
					return false
				}
				return guardTypeMatches(&binding, entry.file)
			}
		}
		return &copy
	}
	return copyTree(node)
}
func resolveBindingTargets(binding *ruleBinding, catalog *ruleCatalog, input []scanTarget, session *rootResolution) ([]scanTarget, error) {
	if binding.guard {
		roots, err := binding.context.resolve(input, catalog.home, session)
		if binding.rootsOnly {
			roots = append([]scanTarget(nil), roots...)
			for index := range roots {
				roots[index].rule = appRule{Entry: "directory", Name: binding.id}
				roots[index].appName = binding.id
			}
		}
		return roots, err
	}
	roots := input
	if binding.rule.Scope == "roots" || binding.rule.Scope == "project" {
		var err error
		roots, err = binding.context.resolve(input, catalog.home, session)
		if err != nil {
			return nil, err
		}
		if len(roots) == 0 {
			return nil, nil
		}
	}
	preset := appPreset{ID: binding.id, Name: binding.title, Rules: []appRule{binding.rule}}
	return resolveAppTargets([]string{binding.id}, []appPreset{preset}, catalog.home, roots...)
}

func allBindings(node *searchNode) []*ruleBinding {
	if node == nil {
		return nil
	}
	var result []*ruleBinding
	if node.binding != nil {
		result = append(result, node.binding)
	}
	for _, child := range node.children {
		result = append(result, allBindings(child)...)
	}
	return result
}

func markSourceTypes(node *searchNode) *searchNode {
	if node == nil {
		return nil
	}
	copy := *node
	copy.sourceType = true
	copy.children = nil
	for _, child := range node.children {
		copy.children = append(copy.children, markSourceTypes(child))
	}
	return &copy
}
