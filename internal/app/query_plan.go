package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type queryPlan struct {
	tree             *treeProgram
	keepChildren     bool
	forceDirectories bool
	index            *indexSession
	indexNativeRoots []scanTarget
	rawFiles         []fileEntry
	rawValid         bool
	measurements     map[string]*directoryNode
	resolution       *rootResolution
	scanned          bool
	presentation     *presentationEngine
	contexts         map[string][]*searchNode
	catalog          *ruleCatalog
	query            string
	node             *searchNode
	branches         []*searchNode
	roots            []scanTarget
	native           findQuery
}
type queryScan struct {
	refresh        []refreshScope
	needsLabels    bool
	canonicalPaths bool
	fastWalk       bool
	target         scanTarget
	node           *searchNode
	find           findQuery
	exact          bool
}

func newQueryPlan(query string, catalog *ruleCatalog, native findQuery) (*queryPlan, error) {
	parsed, err := parseSearchWithRules(query, catalog, true)
	if err != nil {
		return nil, err
	}
	count := 0
	contexts := map[string][]*searchNode{}
	var expand func(*searchNode, *rootContext, []string) (*searchNode, error)
	expand = func(node *searchNode, scope *rootContext, parents []string) (*searchNode, error) {
		if node == nil {
			return nil, nil
		}
		count++
		if count > 8192 {
			return nil, fmt.Errorf("%s", tr("规则展开过于复杂（最多 8192 个节点）"))
		}
		if node.token.mode == "rule" {
			if len(catalog.sources[node.token.value]) > 0 {
				source, err := catalog.expandSource(node.token.value, scope, parents, expand)
				if err != nil {
					return nil, err
				}
				branches, err := queryBranches(normalizeQueryNegation(source, false))
				if err != nil {
					return nil, err
				}
				for index, branch := range branches {
					branches[index] = shadowSourceGuards(branch)
				}
				contexts[node.token.value] = append(contexts[node.token.value], searchGroup(searchOr, branches...))
				return source, nil
			}
			if nested, ok := catalog.queries[node.token.value]; ok {
				return expand(nested.node, scope, parents)
			}
			var alternatives []*searchNode
			for _, original := range catalog.bindings[node.token.value] {
				copy := *original
				copy.context = scope
				copy.parentGuards = append([]string(nil), parents...)
				binding := &copy
				leaf := &searchNode{kind: searchTerm, token: node.token, binding: binding}
				leaf.match = func(entry searchEntry) bool { return catalog.matchesBinding(binding, entry.file) }
				alternatives = append(alternatives, leaf)
			}
			return searchGroup(searchOr, alternatives...), nil
		}
		copy := *node
		copy.children = nil
		for _, child := range node.children {
			next, err := expand(child, scope, parents)
			if err != nil {
				return nil, err
			}
			copy.children = append(copy.children, next)
		}
		return &copy, nil
	}
	node, err := expand(parsed.node, nil, nil)
	if err != nil {
		return nil, err
	}
	node = normalizeQueryNegation(node, false)
	branchBudget := 256
	for _, binding := range allBindings(node) {
		if catalog.treeOwn[binding.id] != nil {
			branchBudget = 4096
			break
		}
	}
	branches, err := queryBranchesLimit(node, branchBudget)
	if err != nil {
		return nil, err
	}
	for index, branch := range branches {
		branches[index] = shadowSourceGuards(branch)
	}
	plan := &queryPlan{contexts: contexts, catalog: catalog, query: query, node: node, branches: branches, native: native}
	plan.tree = newTreeProgram(catalog, node)
	if plan.tree != nil {
		plan.keepChildren = true
	}
	return plan, nil
}

// Normalize NOT before choosing sources, so double negation and De Morgan's
// laws discover the same positive rules as their equivalent expressions.
func normalizeQueryNegation(node *searchNode, negated bool) *searchNode {
	if node == nil {
		return nil
	}
	if node.kind == searchNot {
		return normalizeQueryNegation(node.children[0], !negated)
	}
	if node.kind == searchOpen || node.kind == searchOr {
		kind := node.kind
		if negated {
			if kind == searchOpen {
				kind = searchOr
			} else {
				kind = searchOpen
			}
		}
		var children []*searchNode
		for _, child := range node.children {
			children = append(children, normalizeQueryNegation(child, negated))
		}
		return searchGroup(kind, children...)
	}
	if negated {
		return &searchNode{kind: searchNot, children: []*searchNode{node}}
	}
	return node
}

func positiveBindings(node *searchNode) []*ruleBinding {
	if node == nil || node.kind == searchNot {
		return nil
	}
	if node.binding != nil {
		return []*ruleBinding{node.binding}
	}
	var result []*ruleBinding
	for _, child := range node.children {
		result = append(result, positiveBindings(child)...)
	}
	return result
}

// Split only disjunctions which can introduce different sources. Ordinary
// Boolean predicates remain trees. Bound expansion prevents exponential plans.
func queryBranches(node *searchNode) ([]*searchNode, error) {
	return queryBranchesLimit(node, 256)
}
func queryBranchesLimit(node *searchNode, limit int) ([]*searchNode, error) {
	if node == nil || node.kind == searchNot || len(positiveBindings(node)) == 0 {
		return []*searchNode{node}, nil
	}
	if node.kind == searchOr {
		var result []*searchNode
		for _, child := range node.children {
			branches, err := queryBranchesLimit(child, limit)
			if err != nil {
				return nil, err
			}
			result = append(result, branches...)
			if len(result) > limit {
				return nil, fmt.Errorf("query exceeds %d scan branches", limit)
			}
		}
		return result, nil
	}
	if node.kind == searchOpen {
		groups := []*searchNode{nil}
		for _, child := range node.children {
			branches, err := queryBranchesLimit(child, limit)
			if err != nil {
				return nil, err
			}
			if len(groups)*len(branches) > limit {
				return nil, fmt.Errorf("query exceeds %d scan branches", limit)
			}
			var next []*searchNode
			for _, group := range groups {
				for _, branch := range branches {
					if group == nil {
						next = append(next, branch)
					} else {
						next = append(next, searchGroup(searchOpen, group, branch))
					}
				}
			}
			groups = next
		}
		return groups, nil
	}
	return []*searchNode{node}, nil
}
func branchBindings(node *searchNode) []*ruleBinding {
	bindings := positiveBindings(node)
	var restrictive []*ruleBinding
	for _, binding := range bindings {
		if !binding.guard && binding.rule.Scope != "roots" {
			restrictive = append(restrictive, binding)
		}
	}
	if len(restrictive) > 0 {
		return restrictive
	}
	var guards []*ruleBinding
	for _, binding := range bindings {
		if binding.guard && !binding.skipRoot {
			guards = append(guards, binding)
		}
	}
	if len(guards) > 0 {
		return guards
	}
	return bindings
}
func (plan *queryPlan) needsRoots() bool {
	for _, branch := range plan.branches {
		bindings := branchBindings(branch)
		if len(bindings) == 0 {
			return true
		}
		for _, binding := range bindings {
			if (binding.rule.Scope == "roots" || binding.rule.Scope == "project") && binding.context.needsInput() {
				return true
			}
		}
	}
	return false
}
func queryHasType(node *searchNode) bool {
	if node == nil {
		return false
	}
	if node.kind == searchNot && node.children[0].binding != nil && node.children[0].binding.guard {
		return false
	}
	if node.binding != nil && node.binding.guard {
		return node.binding.guardKind == "directory"
	}
	if node.token.mode == "type" && !node.sourceType {
		return true
	}
	for _, child := range node.children {
		if queryHasType(child) {
			return true
		}
	}
	return false
}
func queryCouldMatchDirectory(node *searchNode) bool {
	if node == nil {
		return true
	}
	if node.binding != nil && node.binding.guard {
		return node.binding.guardKind == "directory"
	}
	if node.token.mode == "type" {
		value := strings.ToLower(node.token.value)
		return value == "d"
	}
	if node.kind == searchNot {
		child := node.children[0]
		if child.token.mode == "type" {
			return !queryCouldMatchDirectory(child)
		}
		return true
	}
	if node.kind == searchOpen {
		for _, child := range node.children {
			if !queryCouldMatchDirectory(child) {
				return false
			}
		}
	}
	if node.kind == searchOr {
		for _, child := range node.children {
			if queryCouldMatchDirectory(child) {
				return true
			}
		}
		return false
	}
	return true
}

func (plan *queryPlan) resolve() ([]queryScan, error) {
	if plan.resolution == nil {
		plan.resolution = newRootResolution(context.Background())
	}
	var tasks []queryScan
	fileTasks := map[fileScanKey]int{}
	for _, branch := range plan.branches {
		var targets []scanTarget
		bindings := branchBindings(branch)
		if len(bindings) == 0 {
			targets = append(targets, plan.roots...)
		}
		for _, binding := range bindings {
			resolved, err := resolveBindingTargets(binding, plan.catalog, plan.roots, plan.resolution)
			if err != nil {
				return nil, err
			}
			targets = append(targets, resolved...)
		}
		for _, target := range targets {
			// All filters are in the query tree; the source only controls
			// discovery and whether this is a whole-directory operation.
			target.filter = fileFilter{}
			if target.rule.Entry != "directory" {
				key := fileTargetKey(target, plan.native)
				if index, ok := fileTasks[key]; ok {
					tasks[index].node = searchGroup(searchOr, tasks[index].node, branch)
					continue
				}
				fileTasks[key] = len(tasks)
			}
			tasks = append(tasks, queryScan{target: target, node: branch})
		}
	}
	for index := range tasks {
		task := &tasks[index]
		if !plan.native.active() && !queryUsesFindPaths(task.node) && !queryUsesFindPaths(task.target.prune) {
			task.target.findRoot = task.target.root
		}
		directories := plan.forceDirectories || task.target.rule.Entry == "directory" || plan.native.includesDirectories() ||
			(queryHasType(task.node) && queryCouldMatchDirectory(task.node))
		absolutePaths := filepath.IsAbs(task.target.findRoot) && filepath.Clean(task.target.findRoot) == task.target.root
		basicRegex := true
		for _, flag := range plan.native.flags {
			basicRegex = basicRegex && !strings.Contains(flag, "E")
		}
		expression, exact := compileQueryFind(task.node, directories, absolutePaths, plan.catalog, queryFindContext{root: task.target.findRoot, basicRegex: basicRegex})
		task.exact = exact
		task.needsLabels = queryUsesLabels(task.node, plan.catalog)
		task.find = findQuery{omitNativeType: !directories, flags: append([]string(nil), plan.native.flags...), directories: directories, deferCollapse: true}
		if len(plan.native.expression) > 0 {
			task.find.expression = append(task.find.expression, "(")
			task.find.expression = append(task.find.expression, plan.native.expression...)
			task.find.expression = append(task.find.expression, ")", "-a")
		}
		task.find.expression = append(task.find.expression, expression...)
		if task.target.prune != nil {
			prune, _ := compileQueryFind(task.target.prune, true, absolutePaths, plan.catalog)
			body := task.find.expression
			task.find.expression = append([]string{"(", "-type", "d", "-a", "("}, prune...)
			task.find.expression = append(task.find.expression, ")", "-a", "-prune", "-o", "-true", ")", "-a", "(")
			task.find.expression = append(task.find.expression, body...)
			task.find.expression = append(task.find.expression, ")")
		}
		_, maximum := queryDepthRange(task.node)
		if maximum >= 0 && !containsString(plan.native.expression, "-prune") && !containsString(plan.native.expression, "-quit") {
			task.find.expression = append(task.find.expression, "-a", "-maxdepth", strconv.FormatInt(maximum, 10))
		}
		task.fastWalk = !plan.native.active() && !directories && task.target.rule.Entry != "directory" && !queryHasDepth(task.node) && (!queryUsesFindPaths(task.node) || absolutePaths)
		task.canonicalPaths = absolutePaths
		for _, flag := range task.find.flags {
			if strings.ContainsAny(flag, "LH") {
				task.canonicalPaths = false
				break
			}
		}
		if task.target.rule.Entry == "directory" && task.target.rule.Scope != "project" {
			task.find.expression = append(task.find.expression, "-a", "-maxdepth", "0")
		}
	}
	return tasks, nil
}
func (plan *queryPlan) scan(ctx context.Context, excluded ...string) scanResult {
	return plan.scanChanged(ctx, nil, nil, excluded...)
}

func (plan *queryPlan) scanChanged(ctx context.Context, changes *fileChanges, previous []scanTarget, excluded ...string) scanResult {
	if plan.index != nil {
		if plan.index.kind == indexQuery {
			return plan.scanQueryIndex(ctx, changes, excluded...)
		}
		return plan.scanIndexed(ctx, changes, excluded...)
	}
	return plan.scanDirect(ctx, changes, previous, excluded...)
}

func (plan *queryPlan) scanDirect(ctx context.Context, changes *fileChanges, previous []scanTarget, excluded ...string) scanResult {
	result := scanResult{targets: []scanTarget{}}
	sink, _ := ctx.Value(sqliteSinkKey{}).(*sqliteListWriter)
	if plan.resolution == nil || plan.scanned {
		plan.resolution = newRootResolution(ctx)
	} else {
		plan.resolution.ctx = ctx
	}
	plan.scanned = true
	tasks, err := plan.resolve()
	if err != nil {
		result.err = err
		return result
	}
	for _, task := range tasks {
		result.targets = append(result.targets, task.target)
	}
	allTasks := tasks
	if changes != nil && !plan.rawValid && sink == nil {
		changes = &fileChanges{Rescan: true}
	}
	fullRefresh := false
	for _, flag := range plan.native.flags {
		fullRefresh = fullRefresh || strings.ContainsAny(flag, "LHd")
	}
	fullRefresh = fullRefresh || containsString(plan.native.expression, "-depth") || containsString(plan.native.expression, "-quit")
	// Canonical results reached through symlinks can be outside a task root;
	// depth-first/quit queries also depend on the complete traversal order.
	if changes != nil && !changes.Rescan && !fullRefresh {
		result.partial = true
		scopes := plan.refreshScopes(tasks, previous, *changes)
		for _, scope := range scopes {
			if scope.tree {
				result.refreshedRoots = append(result.refreshedRoots, scope.path)
			} else {
				result.refreshedPaths = append(result.refreshedPaths, scope.path)
			}
		}
		tasks = scopedQueryTasks(tasks, scopes)
		if sink != nil {
			if err := sink.invalidate(result.refreshedRoots, result.refreshedPaths); err != nil {
				return scanResult{err: err}
			}
		}
	}
	measureChanges := changes
	if !result.partial {
		measureChanges = nil
	}
	measurements, err := newDirectoryMeasurements(ctx, plan.measurements, measureChanges)
	if err != nil {
		result.err = err
		return result
	}
	ctx = context.WithValue(ctx, directoryMeasurementKey{}, measurements)
	if plan.presentation == nil && queryUsesLabels(plan.node, plan.catalog) {
		classifiers, badges := builtinPresentation()
		engine, err := newPresentationEngine(appConfiguration{Classifiers: classifiers, Badges: badges}, plan.catalog)
		if err != nil {
			result.err = err
			return result
		}
		plan.presentation = engine
	}
	var presentation *presentationSession
	if plan.presentation != nil {
		presentation = plan.presentation.session()
	}
	now := time.Now()
	annotations, err := newRuleAnnotations(plan.catalog, plan.roots, plan)
	if err != nil {
		result.err = err
		return result
	}
	treeSession, err := newTreeSession(plan, annotations)
	if err != nil {
		return scanResult{err: err}
	}
	for _, err := range plan.resolution.skips {
		result.recordSkip(err)
	}
	deduplicate := false
	for index, task := range tasks {
		if !task.canonicalPaths {
			deduplicate = true
		}
		for _, other := range tasks[:index] {
			if pathWithinDirectory(task.target.root, other.target.root) || pathWithinDirectory(other.target.root, task.target.root) {
				deduplicate = true
			}
		}
	}
	var seen map[string]bool
	var snapshots map[string]fileEntry
	if deduplicate {
		seen = map[string]bool{}
		snapshots = map[string]fileEntry{}
	}
	parents := map[string]string{}
	var entries entryBuilder
	for _, task := range tasks {
		if ctx.Err() != nil {
			result.err = errors.Join(result.err, ctx.Err())
			break
		}
		if changes != nil {
			if _, err := os.Lstat(task.target.root); os.IsNotExist(err) {
				continue
			}
		}
		var processing scanResult
		hasDepth := queryHasDepth(task.node)
		findPaths := queryUsesFindPaths(task.node)
		candidateDepth := -1
		candidateFindPath := ""
		consume := func(file fileEntry) {
			if processing.err != nil {
				return
			}
			if ignore, ok := ctx.Value(indexIgnoreKey{}).(func(string) bool); ok && ignore(file.path) {
				return
			}
			path, pathErr := file.path, error(nil)
			findPath := candidateFindPath
			if findPaths && findPath == "" {
				findPath = queryFindPath(file.path, task.target.root, task.target.findRoot)
			}
			depth := candidateDepth
			if hasDepth && depth < 0 {
				depth = relativeScanDepth(task.target.root, file.path)
			}

			if !task.canonicalPaths {
				path, pathErr = canonicalQueryPath(file.path, parents)
			}
			if pathErr != nil {
				processing.recordSkip(pathErr)
				return
			}
			file.path = path
			if task.target.prunesPath(path) || seen[path] {
				return
			}
			if cached, ok := snapshots[path]; ok {
				file = cached
			} else {
				annotations.apply(&file, now)
				if snapshots != nil {
					snapshots[path] = file
				}
			}
			if treeSession != nil {
				if err := treeSession.classify(ctx, &file, now, annotations, presentation); err != nil {
					processing.err = err
					return
				}
			} else if task.needsLabels && presentation != nil && !file.presentation.ready {
				presentation.apply(ctx, &file, now)
				annotations.refreshLabels(&file, now)
			}
			entry := searchEntry{full: file.path, folded: file.foldedPath, file: file, now: now, depth: depth, findPath: findPath}
			if !task.node.matches(entry) || seen[path] {
				return
			}
			if presentation != nil && !file.presentation.ready {
				presentation.apply(ctx, &file, now)
			}
			if snapshots != nil {
				snapshots[path] = file
			}
			if seen != nil {
				seen[path] = true
			}
			if sink != nil {
				sink.append(file)
			} else {
				entries.append(file)
			}
			result.bytes += file.size
		}
		var batch scanResult
		if task.fastWalk {
			scopes := task.refresh
			if scopes == nil {
				scopes = []refreshScope{{task.target.root, true}}
			}
			for _, scope := range scopes {
				info, err := os.Lstat(scope.path)
				if os.IsNotExist(err) {
					continue
				}
				if err != nil {
					batch.recordSkip(err)
					continue
				}
				if info.IsDir() && !scope.tree {
					continue
				}
				batch.add(scanQueryFiles(ctx, scope.path, task.node, excluded, consume, task.target.prunesDirectory))
			}
		} else if task.target.rule.Entry != "directory" {
			task.find.trackDepth = hasDepth
			if plan.tree == nil && sink != nil && sink.checkpoint != nil && !task.needsLabels && !queryNeedsDirectorySize(task.node) {
				task.find.previewDirectory = func(file fileEntry, depth int, findPath string) {
					annotations.apply(&file, now)
					entry := searchEntry{full: file.path, folded: file.foldedPath, file: file, now: now, depth: depth, findPath: findPath}
					if task.node.matches(entry) && !seen[file.path] {
						if presentation != nil {
							presentation.apply(ctx, &file, now)
						}
						sink.append(file)
					}
				}
				task.find.previewReady = sink.checkpoint
			}
			batch = streamWithFind(ctx, task.target.findRoot, task.find, fileFilter{}, func(file fileEntry, depth int, findPath string) {
				candidateDepth = depth
				candidateFindPath = findPath
				consume(file)
				candidateDepth = -1
				candidateFindPath = ""
			})
		} else {
			allowed := map[string]bool{}
			paths, findErr := findQueryPaths(ctx, task.target.findRoot, task.find)
			normalization := scanResult{}
			for _, path := range paths {
				normalized, normalizeErr := canonicalQueryPath(path, parents)
				if normalizeErr != nil {
					normalization.recordSkip(normalizeErr)
					continue
				}
				allowed[normalized] = true
			}
			if task.target.rule.Scope == "project" && len(allowed) > 0 {
				scopes := task.refresh
				if scopes == nil {
					scopes = []refreshScope{{task.target.root, true}}
				}
				for _, scope := range scopes {
					info, err := os.Lstat(scope.path)
					if os.IsNotExist(err) || err == nil && !info.IsDir() {
						continue
					}
					if err != nil {
						batch.recordSkip(err)
						continue
					}
					batch.add(scanProjectDirectoriesFrom(ctx, []scanTarget{task.target}, scope.path, scope.tree, allowed, excluded...))
				}
			} else if allowed[task.target.root] {
				file, entryErr := directoryEntry(ctx, task.target.root, task.target)
				if !errors.Is(entryErr, os.ErrNotExist) {
					batch.err = entryErr
				}
				if entryErr == nil {
					batch.files = []fileEntry{file}
				}
			}
			batch.err = errors.Join(findErr, batch.err)
			batch.skipped += normalization.skipped
			if batch.firstErr == nil {
				batch.firstErr = normalization.firstErr
			}
			kept := batch.files[:0]
			for _, file := range batch.files {
				if allowed[file.path] {
					kept = append(kept, file)
				}
			}
			batch.files = kept
		}
		for _, file := range batch.files {
			consume(file)
		}
		batch.skipped += processing.skipped
		batch.err = errors.Join(batch.err, processing.err)
		if batch.firstErr == nil {
			batch.firstErr = processing.firstErr
		}
		result.skipped += batch.skipped
		if result.firstErr == nil {
			result.firstErr = batch.firstErr
		}
		if batch.err != nil {
			result.err = errors.Join(result.err, fmt.Errorf("%s：%w", task.target.root, batch.err))
		}
	}
	result.files = entries.finish()
	if sink != nil {
		result.err = errors.Join(result.err, sink.err)
		plan.rawFiles = nil
		plan.rawValid = result.err == nil && result.skipped == 0
		plan.measurements = measurements.roots
		return result
	}
	var roots []string
	for _, task := range allTasks {
		roots = append(roots, task.target.root)
	}
	for _, directory := range excluded {
		result = omitCollectedFiles(result, directory, roots...)
	}
	if result.partial {
		// Keep uncollapsed matches so a parent becoming ineligible can reveal
		// its cached descendants without rescanning unrelated subtrees.
		result.files = mergeLiveResults(plan.rawFiles, result)
		result.materialized = true
		result.bytes = 0
		for _, file := range result.files {
			result.bytes += file.size
		}
	}
	if result.err == nil && result.skipped == 0 {
		if containsDirectories(result.files) {
			plan.rawFiles = append([]fileEntry(nil), result.files...)
		} else {
			// Published file arrays are immutable in the UI; pure file queries
			// can share this snapshot instead of retaining a second full copy.
			plan.rawFiles = result.files
		}
		plan.rawValid = true
		plan.measurements = measurements.roots
	} else if !result.partial {
		plan.rawValid = false
	}
	if !plan.keepChildren {
		result = collapseDirectoryEntries(result)
	}
	if presentation != nil {
		finalizePresentations(result.files)
	}
	return result
}

func queryNeedsDirectorySize(node *searchNode) bool {
	if node == nil {
		return false
	}
	if node.token.mode == "size" {
		return true
	}
	for _, child := range node.children {
		if queryNeedsDirectorySize(child) {
			return true
		}
	}
	return false
}
func canonicalQueryPath(path string, parents map[string]string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(absolute)
	resolved, ok := parents[parent]
	if !ok {
		resolved, err = filepath.EvalSymlinks(parent)
		if err != nil {
			return "", err
		}
		parents[parent] = resolved
	}
	return filepath.Join(resolved, filepath.Base(absolute)), nil
}

func findQueryPaths(ctx context.Context, root string, query findQuery) ([]string, error) {
	command := exec.CommandContext(ctx, "/usr/bin/find", query.arguments(root)...)
	var stderr findErrorOutput
	command.Stderr = &stderr
	output, err := command.Output()
	var paths []string
	for _, path := range strings.Split(string(output), "\x00") {
		if path != "" {
			paths = append(paths, path)
		}
	}
	if ctx.Err() != nil {
		return paths, ctx.Err()
	}
	if err != nil {
		return paths, fmt.Errorf(tr("find 查询未完成：%w"), commandError(err, stderr.data))
	}
	return paths, nil
}
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
func (plan *queryPlan) explain(out io.Writer) error {
	tasks, err := plan.resolve()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, tr("查询：%s\n原生 find 条件与查询整体 AND 组合。\n"), plan.query)
	if plan.tree != nil {
		ids := make([]string, 0, len(plan.tree.Nodes))
		for id := range plan.tree.Nodes {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		fmt.Fprintln(out, tr("递归规则：各节点 query 独立，按来源 OR；聚合仅组织视图。"))
		for _, id := range ids {
			node := plan.tree.Nodes[id]
			if node.Spec.Query != "" {
				fmt.Fprintf(out, "  %s: %s\n", safeText(id), safeText(node.Spec.Query))
			}
		}
	}
	for _, err := range plan.resolution.skips {
		fmt.Fprintf(out, tr("跳过无法访问的来源：%s\n"), safeText(err.Error()))
	}
	if len(tasks) == 0 {
		fmt.Fprintln(out, tr("没有匹配的扫描目录。"))
	}
	for index, task := range tasks {
		kind := tr("文件")
		if task.find.directories {
			kind = tr("文件/目录")
		}
		if task.target.rule.Entry == "directory" {
			kind = tr("整目录")
		}
		fmt.Fprintf(out, "\n%d. %s · %s\n", index+1, kind, task.target.root)
		backend := "find"
		if task.fastWalk {
			backend = "Go"
		}
		fmt.Fprintf(out, tr("执行：%s（下方为等效 find 参数）\n"), backend)
		args := append([]string{"/usr/bin/find"}, task.find.arguments(task.target.findRoot)...)
		for index, arg := range args {
			args[index] = shellQuote(arg)
		}
		fmt.Fprintln(out, strings.Join(args, " "))
		if !task.exact {
			fmt.Fprintln(out, tr("补充判断：完整查询（正则、规则标识或目录汇总大小等）。"))
		}
	}
	return nil
}
