package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type indexInventoryKey struct{}
type indexPriorityKey struct{}
type indexInventory struct{ roots map[string]*directoryNode }

func (inventory *indexInventory) lookup(path string) *directoryNode {
	for ancestor := path; ; ancestor = filepath.Dir(ancestor) {
		if node, exists := inventory.roots[ancestor]; exists {
			relative, _ := filepath.Rel(ancestor, path)
			if relative != "." {
				for _, component := range strings.Split(relative, string(filepath.Separator)) {
					if node != nil {
						node = node.children[component]
					}
				}
			}
			return node
		}
		if filepath.Dir(ancestor) == ancestor {
			break
		}
	}
	return nil
}

func scanFileInfo(ctx context.Context, path string) (fs.FileInfo, error) {
	if inventory, ok := ctx.Value(indexInventoryKey{}).(*indexInventory); ok {
		if node := inventory.lookup(path); node != nil {
			return node.info, nil
		}
		return nil, &os.PathError{Op: "index", Path: path, Err: os.ErrNotExist}
	}
	return os.Lstat(path)
}

func (inventory *indexInventory) hasMarker(path string, patterns []string, regular bool) bool {
	node := inventory.lookup(path)
	if node == nil {
		return false
	}
	for name, child := range node.children {
		if matchesDirectoryName(patterns, name) && (!regular || child.info.Mode().IsRegular()) {
			return true
		}
	}
	return false
}

func hasProjectMarkerContext(ctx context.Context, directory string, patterns []string) bool {
	if inventory, ok := ctx.Value(indexInventoryKey{}).(*indexInventory); ok {
		return inventory.hasMarker(directory, patterns, false)
	}
	return hasProjectMarker(directory, patterns)
}

func (plan *queryPlan) scanIndexed(ctx context.Context, changes *fileChanges, excluded ...string) scanResult {
	session := plan.index
	session.opMu.Lock()
	defer session.opMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.ctx, cancel)
	defer stop()
	defer cancel()
	if err := ctx.Err(); err != nil {
		return scanResult{err: err}
	}
	if err := session.refresh(ctx, changes); err != nil {
		return scanResult{err: err}
	}
	// The inventory deliberately never traverses symlinks. Native -H/-L queries
	// need a filesystem traversal to include entries beyond that inventory.
	if plan.native.followsLink(session.roots[0], session.roots[0]) {
		live := *plan
		live.index = nil
		return live.scanChanged(ctx, changes, plan.roots, excluded...)
	}
	inventory := &indexInventory{roots: session.trees}
	ctx = context.WithValue(ctx, indexInventoryKey{}, inventory)
	ctx = context.WithValue(ctx, directoryMeasurementKey{}, &directoryMeasurements{roots: session.trees})
	plan.resolution = newRootResolution(ctx)
	tasks, err := plan.resolve()
	if err != nil {
		return scanResult{err: err}
	}
	annotations, err := newRuleAnnotations(plan.catalog, plan.roots, plan)
	if err != nil {
		return scanResult{err: err}
	}
	annotations.inventory = inventory
	treeSession, err := newTreeSession(plan, annotations)
	if err != nil {
		return scanResult{err: err}
	}
	var presentation *presentationSession
	if plan.presentation != nil {
		presentation = plan.presentation.session()
	}
	node := searchGroup(searchOr, plan.branches...)
	findPaths := queryUsesFindPaths(node)
	labels := queryUsesLabels(node, plan.catalog)
	directories := plan.forceDirectories || plan.native.includesDirectories() || queryHasType(node) && queryCouldMatchDirectory(node)
	for _, binding := range positiveBindings(node) {
		directories = directories || binding.rule.Entry == "directory" || binding.guard && binding.guardKind == "directory"
	}
	native, cachedNative := compileIndexedFind(plan.native)
	hasNative := plan.native.active()
	result := scanResult{targets: append([]scanTarget(nil), plan.roots...), materialized: true}
	var seen map[string]bool
	for index, root := range plan.roots {
		for _, other := range plan.roots[:index] {
			if pathsOverlap(root.root, other.root) {
				seen = map[string]bool{}
				break
			}
		}
	}
	var entries entryBuilder
	sink, _ := ctx.Value(sqliteSinkKey{}).(*sqliteListWriter)
	now := time.Now()
	priorities, _ := ctx.Value(indexPriorityKey{}).([]string)
	prioritize := len(priorities) > 0 && !hasNative
	priorityDone := map[string]bool{}
	var traversals []func()
	scans := []queryScan{}
	pruned := false
	for _, task := range tasks {
		pruned = pruned || task.target.prune != nil
	}
	if pruned {
		scans = tasks
		seen = map[string]bool{}
		prioritize = false
	} else {
		for _, root := range plan.roots {
			scans = append(scans, queryScan{target: root, node: node})
		}
	}
	for _, scan := range scans {
		root, node := scan.target, scan.node
		_, queryMaximum := queryDepthRange(node)
		lexicalRoot := root.findRoot
		if lexicalRoot == "" {
			lexicalRoot = root.root
		}
		for _, original := range plan.indexNativeRoots {
			if pruned {
				break
			}
			if original.root == root.root {
				lexicalRoot = original.findRoot
				break
			}
		}
		var allowed map[string]bool
		if !cachedNative {
			query := plan.native
			query.directories = directories
			paths, err := findQueryPaths(ctx, lexicalRoot, query)
			if err != nil {
				return scanResult{err: err}
			}
			allowed = map[string]bool{}
			parents := map[string]string{}
			for _, path := range paths {
				if canonical, err := canonicalQueryPath(path, parents); err == nil {
					allowed[canonical] = true
				}
			}
		}
		target := scanTarget{root: root.root, appName: "find", rule: appRule{Name: tr("find 匹配目录"), Scope: "project", Entry: "directory", ProjectMarkers: []string{".git", "package.json", "pyproject.toml", "Cargo.toml", "Package.swift", "go.mod", "*.xcodeproj", "*.xcworkspace"}}}
		// The predicate takes a pointer. Reuse one frame so escape analysis
		// cannot turn this into a large heap allocation for every file.
		nativeEntry := &indexedFindEntry{now: now}
		priorityPhase := prioritize
		var visit func(string, *directoryNode, int)
		visit = func(path string, item *directoryNode, depth int) {
			if !priorityPhase && priorityDone[path] {
				return
			}
			if item == nil || ctx.Err() != nil || root.prunesPath(path) || cachedNative && native.maximum >= 0 && depth > native.maximum || queryMaximum >= 0 && int64(depth) > queryMaximum {
				return
			}
			file := fileEntry{path: path, name: item.info.Name(), size: item.info.Size(), modified: item.info.ModTime(), info: item.info}
			lexical := path
			if hasNative || findPaths {
				lexical = queryFindPath(path, root.root, lexicalRoot)
			}
			match, prune := true, item.info.IsDir() && root.prunesDirectory(path)
			if hasNative {
				match = allowed[path]
				if cachedNative {
					nativeEntry.file, nativeEntry.path, nativeEntry.node, nativeEntry.depth, nativeEntry.prune = file, lexical, item, depth, false
					match = depth >= native.minimum && native.predicate(nativeEntry)
					prune = prune || nativeEntry.prune
				}
			}
			if match && !seen[path] && (item.info.Mode().IsRegular() || directories && item.info.IsDir()) {
				if item.info.Mode().IsRegular() && node != nil {
					file.foldedName, file.foldedPath = strings.ToLower(file.name), strings.ToLower(path)
					if necessary, _ := cheapFileMatch(node, searchEntry{full: path, folded: file.foldedPath, file: file, now: now, findPath: lexical}, true); !necessary {
						return
					}
				}
				if item.info.IsDir() {
					var err error
					file, err = directoryEntry(ctx, path, target)
					if err != nil {
						result.recordSkip(err)
						return
					}
				}
				annotations.apply(&file, now)
				if treeSession != nil {
					if err := treeSession.classify(ctx, &file, now, annotations, presentation); err != nil {
						result.err = errors.Join(result.err, err)
						return
					}
				} else if labels && presentation != nil {
					presentation.apply(ctx, &file, now)
					annotations.refreshLabels(&file, now)
				}
				if node.matches(searchEntry{full: path, folded: file.foldedPath, file: file, now: now, depth: depth, findPath: lexical}) {
					if presentation != nil && !file.presentation.ready {
						presentation.apply(ctx, &file, now)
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
			}
			if !prune {
				for name, child := range item.children {
					if ctx.Err() != nil {
						break
					}
					visit(filepath.Join(path, name), child, depth+1)
				}
			}
		}
		if prioritize {
			for _, path := range priorities {
				if !pathWithinDirectory(path, root.root) {
					continue
				}
				item := inventory.lookup(path)
				if item == nil || !item.info.Mode().IsRegular() {
					continue
				}
				visit(path, item, relativeScanDepth(root.root, path))
				priorityDone[path] = true
			}
			priorityPhase = false
			// Populate cached rows from every source before walking the remaining
			// entries, so switching to a partial SQL list preserves the first screen.
			traversals = append(traversals, func() { visit(root.root, inventory.lookup(root.root), 0) })
		} else {
			visit(root.root, inventory.lookup(root.root), 0)
		}
	}
	for _, visit := range traversals {
		visit()
	}
	if err := ctx.Err(); err != nil {
		return scanResult{err: err}
	}
	result.files = entries.finish()
	if sink != nil {
		result.err = errors.Join(result.err, sink.err)
		return result
	}
	for _, directory := range excluded {
		result = omitCollectedFiles(result, directory, session.rootPaths()...)
	}
	if !plan.keepChildren {
		result = collapseDirectoryEntries(result)
	}
	if presentation != nil {
		finalizePresentations(result.files)
	}
	return result
}

func (session *indexSession) attach(opts *options) {
	opts.index = session
	opts.plan.index = session
	if session.kind == indexQuery {
		return
	}
	opts.plan.indexNativeRoots = append([]scanTarget(nil), opts.ruleRoots...)
	opts.plan.roots = nil
	for _, root := range session.roots {
		opts.plan.roots = append(opts.plan.roots, scanTarget{root: root, findRoot: root})
	}
}
