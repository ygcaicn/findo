package app

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type treeMatch struct {
	Node   string            `json:"node"`
	Root   string            `json:"root"`
	Values map[string]string `json:"values,omitempty"`
}

func (file fileEntry) hasTreeMatch(node string) bool {
	for _, match := range file.treeMatches {
		if match.Node == node {
			return true
		}
	}
	return false
}

type treeProgram struct {
	Nodes map[string]*ruleTreeNode
	Own   map[string]*ruleTreeNode
}

func newTreeProgram(catalog *ruleCatalog, expression *searchNode) *treeProgram {
	program := &treeProgram{Nodes: map[string]*ruleTreeNode{}, Own: map[string]*ruleTreeNode{}}
	for _, binding := range allBindings(expression) {
		if node := catalog.treeOwn[binding.id]; node != nil {
			program.Own[node.OwnID] = node
			for current := node; current != nil; current = current.Parent {
				program.Nodes[current.ID] = current
			}
		}
	}
	if len(program.Own) == 0 {
		return nil
	}
	return program
}

type treeQuery struct {
	node  *ruleTreeNode
	query listSearch
	roots []scanTarget
}
type treeSession struct {
	catalog      *ruleCatalog
	home         string
	queries      []treeQuery
	captures     map[string]*regexp.Regexp
	rootCaptures map[rootCaptureKey]map[string]string
}
type rootCaptureKey struct{ node, root string }

func newTreeSession(plan *queryPlan, annotations *ruleAnnotations) (*treeSession, error) {
	if plan.tree == nil {
		return nil, nil
	}
	session := &treeSession{catalog: plan.catalog, home: plan.catalog.home, captures: map[string]*regexp.Regexp{}, rootCaptures: map[rootCaptureKey]map[string]string{}}
	ids := make([]string, 0, len(plan.tree.Own))
	for id := range plan.tree.Own {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := ids[i], ids[j]
		if plan.catalog.labelDependent[a] != plan.catalog.labelDependent[b] {
			return !plan.catalog.labelDependent[a]
		}
		if plan.catalog.dependencyDepth[a] != plan.catalog.dependencyDepth[b] {
			return plan.catalog.dependencyDepth[a] < plan.catalog.dependencyDepth[b]
		}
		return a < b
	})
	for _, id := range ids {
		node := plan.tree.Own[id]
		expression := node.Spec.Query
		if node.Spec.treeReference != "" {
			expression = "rule:" + node.Spec.treeReference
		} else if !node.Spec.recursive() {
			expression = "rule:" + id
		}
		query, err := parseSearchWithRules(expression, plan.catalog.inNamespace(node.Spec.Namespace), true)
		if err != nil {
			return nil, fmt.Errorf("tree query %s: %w", node.ID, err)
		}
		bindTreeQueryReferences(query.node, plan.catalog)
		var roots []scanTarget
		seen := map[string]bool{}
		ownerGuards := map[string]bool{}
		for _, binding := range annotations.bindings {
			if binding.id == id && binding.guard {
				ownerGuards[binding.guardID] = true
			}
		}
		for _, binding := range annotations.bindings {
			owned := binding.id == id
			if node.Spec.treeReference != "" {
				for _, parent := range binding.parentGuards {
					owned = owned || ownerGuards[parent]
				}
			}
			if !owned {
				continue
			}
			resolved := annotations.roots[binding.key()]
			if len(resolved) == 0 && !binding.guard {
				resolved, err = resolveBindingTargets(binding, plan.catalog, plan.roots, plan.resolution)
				if err != nil {
					return nil, err
				}
			}
			for _, root := range resolved {
				key := root.root + "\x00" + root.findRoot + "\x00" + root.pruneExpression
				if !seen[key] {
					roots = append(roots, root)
					seen[key] = true
				}
			}
		}
		if len(roots) == 0 && node.Roots.Mode == "inherit" {
			roots = plan.roots
		}
		session.queries = append(session.queries, treeQuery{node, query, roots})
	}
	for _, node := range plan.tree.Nodes {
		if node.Spec.Capture != nil {
			compiled, err := regexp.Compile(node.Spec.Capture.Regex)
			if err != nil {
				return nil, err
			}
			session.captures[node.ID] = compiled
		}
	}
	return session, nil
}
func closestTreeRoot(roots []scanTarget, path string) (scanTarget, bool) {
	var chosen scanTarget
	for _, root := range roots {
		if pathWithinDirectory(path, root.root) && !root.prunesPath(path) && (chosen.root == "" || len(root.root) > len(chosen.root)) {
			chosen = root
		}
	}
	return chosen, chosen.root != ""
}
func treeFields(file fileEntry, root string, values map[string]string) map[string]string {
	fields := entryFields(file)
	fields["root.path"], fields["root.name"] = root, filepath.Base(root)
	if relative, err := filepath.Rel(root, file.path); err == nil {
		fields["entry.relative_path"] = relative
	}
	for key, value := range values {
		fields[key] = value
		if !strings.HasPrefix(key, "capture.") {
			fields["meta."+key] = value
		}
	}
	return fields
}

func treeNodeValues(file fileEntry, node, root string, fallback map[string]string) map[string]string {
	for _, match := range file.treeMatches {
		if match.Node == node && match.Root == root {
			return match.Values
		}
	}
	return fallback
}
func treeTemplate(value string, fields map[string]string) (string, bool) {
	valid := true
	result := displayVariable.ReplaceAllStringFunc(value, func(variable string) string {
		key := strings.TrimSuffix(strings.TrimPrefix(variable, "{"), "}")
		text, ok := fields[key]
		if !ok || text == "" {
			valid = false
		}
		return text
	})
	return result, valid
}
func treeChain(node *ruleTreeNode) []*ruleTreeNode {
	var chain []*ruleTreeNode
	for current := node; current != nil; current = current.Parent {
		chain = append(chain, current)
	}
	for left, right := 0, len(chain)-1; left < right; left, right = left+1, right-1 {
		chain[left], chain[right] = chain[right], chain[left]
	}
	return chain
}
func (session *treeSession) apply(ctx context.Context, file *fileEntry, now time.Time, classify ...func()) error {
	if file.treeReady {
		return nil
	}
	file.treeReady = true
	labelsReady := false
	refresh := func() {
		for _, apply := range classify {
			apply()
		}
	}
	for _, program := range session.queries {
		if !labelsReady && session.catalog.labelDependent[program.node.OwnID] {
			refresh()
			labelsReady = true
		}
		root, ok := closestTreeRoot(program.roots, file.path)
		if !ok {
			continue
		}
		entry := searchEntry{full: file.path, folded: file.foldedPath, file: *file, now: now, depth: relativeScanDepth(root.root, file.path), findPath: queryFindPath(file.path, root.root, root.findRoot), ruleMemo: &ruleMemo{}}
		if program.query.node != nil && !program.query.node.matches(entry) {
			continue
		}
		values := map[string]string{}
		for key, value := range file.presentation.metadata {
			values[key] = value
		}
		for _, node := range treeChain(program.node) {
			capture := node.Spec.Capture
			if capture == nil {
				continue
			}
			rootKey := rootCaptureKey{node.ID, root.root}
			rootCapture := strings.HasPrefix(capture.From, "root.")
			if cached, ok := session.rootCaptures[rootKey]; rootCapture && ok {
				for name, value := range cached {
					values[name] = value
				}
				continue
			}
			fields := treeFields(*file, root.root, values)
			matched := session.captures[node.ID].FindStringSubmatch(fields[capture.From])
			var captured map[string]string
			if rootCapture {
				captured = map[string]string{}
				session.rootCaptures[rootKey] = captured
			}
			if matched == nil {
				continue
			}
			for index, name := range session.captures[node.ID].SubexpNames() {
				if name != "" {
					values["capture."+name] = matched[index]
					if captured != nil {
						captured["capture."+name] = matched[index]
					}
				}
			}
		}
		if resolver := program.node.Spec.Resolver; resolver != nil {
			kind := "file"
			if file.isDirectory() {
				kind = "directory"
			}
			response, err := resolver.run(ctx, resolverRequest{Operation: "select", Home: session.home, Roots: []string{root.root}, Values: values, Entry: &resolverEntry{Path: file.path, Name: file.name, Type: kind, Size: file.size}})
			if err != nil {
				return fmt.Errorf("rule %s selection: %w", program.node.ID, err)
			}
			if !*response.Include {
				continue
			}
			for key, value := range response.Values {
				values[key] = safeText(value)
			}
		}
		file.treeMatches = append(file.treeMatches, treeMatch{Node: program.node.ID, Root: root.root, Values: values})
	}
	refresh()
	return nil
}

// A query reference reuses the referenced node's own condition. Public tree
// entry points still scan the subtree OR so navigation can expose descendants.
func bindTreeQueryReferences(node *searchNode, catalog *ruleCatalog) {
	if node == nil {
		return
	}
	if node.token.mode == "rule" {
		if target := catalog.treeNodes[node.token.value]; target != nil && target.OwnID != "" {
			name := target.OwnID
			node.token.value = name
			node.match = func(entry searchEntry) bool { return catalog.matches(name, entry) }
		}
	}
	for _, child := range node.children {
		bindTreeQueryReferences(child, catalog)
	}
}

// Tree classifiers wait for exact root/depth/resolver-aware membership. Ordinary
// classifiers still run before selection, supplying metadata and base labels.
func queryUsesTree(node *searchNode, catalog *ruleCatalog, seen map[string]bool) bool {
	if node == nil {
		return false
	}
	if node.token.mode == "rule" {
		id := node.token.value
		if catalog.treeOwn[id] != nil || catalog.treeNodes[id] != nil {
			return true
		}
		if !seen[id] {
			seen[id] = true
			if queryUsesTree(catalog.queries[id].node, catalog, seen) {
				return true
			}
			for _, source := range catalog.sources[id] {
				if queryUsesTree(source.query.node, catalog, seen) {
					return true
				}
			}
		}
	}
	for _, child := range node.children {
		if queryUsesTree(child, catalog, seen) {
			return true
		}
	}
	return false
}

func (session *treeSession) classify(ctx context.Context, file *fileEntry, now time.Time, annotations *ruleAnnotations, presentation *presentationSession) error {
	if presentation != nil && !file.presentation.ready {
		presentation.apply(ctx, file, now)
	}
	return session.apply(ctx, file, now, func() {
		annotations.apply(file, now)
		if presentation != nil {
			presentation.apply(ctx, file, now)
		}
		annotations.refreshLabels(file, now)
	})
}
