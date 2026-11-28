package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Events invalidate file paths and subtrees; they are not an operation log.
type fileChanges struct {
	LastID  uint64            `json:"last_id"`
	Paths   []string          `json:"paths"`
	Flags   map[string]uint32 `json:"flags"`
	Rescan  bool              `json:"rescan"`
	Restart bool              `json:"restart"`
}

func (changes fileChanges) empty() bool {
	return !changes.Rescan && len(changes.Paths) == 0 && changes.LastID == 0
}

func (changes *fileChanges) merge(other fileChanges) {
	changes.LastID = max(changes.LastID, other.LastID)
	if changes.Rescan || other.Rescan || len(changes.Paths)+len(other.Paths) > 8192 {
		changes.Rescan, changes.Paths, changes.Flags = true, nil, nil
		return
	}
	changes.Paths = append(changes.Paths, other.Paths...)
	sort.Strings(changes.Paths)
	changes.Paths = slices.Compact(changes.Paths)
	if len(other.Flags) > 0 {
		if changes.Flags == nil {
			changes.Flags = map[string]uint32{}
		}
		for path, flags := range other.Flags {
			changes.Flags[path] |= flags
		}
	}
}

func pathsOverlap(a, b string) bool {
	return pathWithinDirectory(a, b) || pathWithinDirectory(b, a)
}

type nativeWatch interface {
	poll() (fileChanges, error)
	close()
}

type liveWatcher struct {
	index        *indexSession
	since        uint64
	mu           sync.Mutex
	ctx          context.Context
	cancel       context.CancelFunc
	source       nativeWatch
	scopes       []string
	dependencies []string
	roots        []string
	excluded     string
	excludeTree  bool
	pending      fileChanges
	restart      bool
}

func newLiveWatcher(opts options) (*liveWatcher, error) {
	if !nativeWatchSupported {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	watcher := &liveWatcher{ctx: ctx, cancel: cancel, excluded: opts.collectPath, index: opts.index, since: ^uint64(0)}
	if opts.index != nil {
		watcher.since = opts.index.since
	}
	if err := watcher.update(opts); err != nil {
		watcher.Close()
		return nil, err
	}
	return watcher, nil
}

func (watcher *liveWatcher) Close() {
	if watcher == nil {
		return
	}
	watcher.cancel()
	watcher.mu.Lock()
	defer watcher.mu.Unlock()
	if watcher.source != nil {
		watcher.source.close()
		watcher.source = nil
	}
}

func (watcher *liveWatcher) update(opts options) error {
	if watcher == nil {
		return nil
	}
	scopes := liveWatchScopes(opts)
	roots := nativeWatchDirectories(scopes)
	watcher.mu.Lock()
	defer watcher.mu.Unlock()
	if watcher.ctx.Err() != nil {
		return nil
	}
	watcher.scopes = scopes
	watcher.dependencies = watchDependencies(opts)
	watcher.excluded = opts.collectPath
	watcher.excludeTree = watchExcludesCollectionTree(opts)
	if slices.Equal(roots, watcher.roots) && !watcher.restart {
		return nil
	}
	var source nativeWatch
	var err error
	if len(roots) > 0 {
		// Start the replacement before stopping the old stream. Reconcile once
		// after changing streams, including changes during source discovery.
		since := watcher.since
		if watcher.source != nil {
			since = ^uint64(0)
		}
		source, err = newNativeWatchFrom(roots, since, watcher.index != nil)
		if err != nil {
			return err
		}
	}
	if watcher.source != nil {
		watcher.source.close()
		watcher.pending.Rescan = true
	}
	watcher.source, watcher.roots = source, roots
	watcher.restart = false
	return nil
}

type watchChangeMsg struct {
	watcher *liveWatcher
	changes fileChanges
	err     error
}

func (watcher *liveWatcher) command() tea.Cmd {
	if watcher == nil {
		return nil
	}
	return func() tea.Msg {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		var pending fileChanges
		var deadline time.Time
		for {
			select {
			case <-watcher.ctx.Done():
				return nil
			case now := <-ticker.C:
				watcher.mu.Lock()
				changes := watcher.pending
				watcher.pending = fileChanges{}
				var err error
				if watcher.source != nil {
					var batch fileChanges
					batch, err = watcher.source.poll()
					watcher.restart = watcher.restart || batch.Restart
					changes.merge(batch)
				}
				filtered := fileChanges{Rescan: changes.Rescan, Flags: changes.Flags}
				if watcher.index != nil {
					filtered.LastID = changes.LastID
				}
				for _, path := range changes.Paths {
					if watcher.index != nil && watcher.index.ignores(path) {
						continue
					}
					if watcher.excludeTree && pathWithinDirectory(path, watcher.excluded) {
						continue
					}
					for _, scope := range watcher.scopes {
						if watchPathRelevant(path, scope, changes.Flags[path], watcher.dependencies) {
							filtered.Paths = append(filtered.Paths, path)
							break
						}
					}
				}
				watcher.mu.Unlock()
				if err != nil {
					return watchChangeMsg{watcher: watcher, err: err}
				}
				pending.merge(filtered)
				if !pending.empty() && deadline.IsZero() {
					deadline = now.Add(500 * time.Millisecond)
				}
				// Fixed windows keep continuous writers from starving refreshes.
				if !deadline.IsZero() && !now.Before(deadline) {
					return watchChangeMsg{watcher: watcher, changes: pending}
				}
			}
		}
	}
}

func watchPathRelevant(path, scope string, flags uint32, dependencies []string) bool {
	if pathWithinDirectory(path, scope) {
		return true
	}
	if pathWithinDirectory(scope, path) {
		return flags == 0 || flags&(watchCreated|watchRemoved|watchRenamed) != 0
	}
	for _, pattern := range dependencies {
		base := ""
		if strings.Contains(pattern, "/") {
			if strings.HasSuffix(path, "/"+pattern) {
				base = strings.TrimSuffix(path, "/"+pattern)
			}
		} else if matchesDirectoryName([]string{pattern}, filepath.Base(path)) {
			base = filepath.Dir(path)
		}
		if base != "" && pathsOverlap(base, scope) {
			return true
		}
	}
	return false
}

func watchDependencies(opts options) []string {
	if opts.index != nil && opts.index.kind != indexQuery || opts.plan == nil {
		return nil
	}
	var dependencies []string
	for _, bindings := range opts.plan.catalog.bindings {
		for _, binding := range bindings {
			dependencies = append(dependencies, binding.rule.DirectoryMarkers...)
			dependencies = append(dependencies, binding.rule.ProjectMarkers...)
			if binding.rule.ProjectPlist != "" {
				dependencies = append(dependencies, binding.rule.ProjectPlist)
			}
		}
	}
	if opts.plan.presentation != nil {
		for _, classifier := range opts.plan.presentation.classifiers {
			if project := classifier.spec.Project; project != nil {
				dependencies = append(dependencies, project.Markers...)
				if project.NameFrom != nil {
					dependencies = append(dependencies, project.NameFrom.File)
				}
			}
		}
	}
	slices.Sort(dependencies)
	return slices.Compact(dependencies)
}

func watchExcludesCollectionTree(opts options) bool {
	if opts.index != nil && opts.index.kind != indexQuery {
		return false
	}
	if opts.collectPath == "" {
		return false
	}
	targets := opts.targets
	if len(targets) == 0 && opts.plan == nil && opts.root != "" {
		targets = []scanTarget{{root: opts.root}}
	}
	for _, target := range targets {
		if target.root != opts.collectPath && pathWithinDirectory(opts.collectPath, target.root) {
			return true
		}
	}
	// An explicitly scanned collection root still includes nested directories.
	return false
}

// Include static glob prefixes so currently missing sources can appear later.
// Resolver programs supply only their currently resolved roots; arbitrary
// external dependencies still require an explicit r refresh.
func liveWatchScopes(opts options) []string {
	if opts.index != nil && opts.index.kind != indexQuery {
		return opts.index.rootPaths()
	}
	var scopes []string
	for _, target := range opts.targets {
		scopes = append(scopes, target.root)
	}
	if opts.plan == nil {
		scopes = append(scopes, opts.root)
	} else {
		for _, root := range opts.plan.roots {
			scopes = append(scopes, root.root)
		}
		for _, branch := range opts.plan.branches {
			for _, binding := range branchBindings(branch) {
				if binding.rule.Scope == "" && !binding.guard {
					for _, pattern := range binding.rule.Paths {
						scopes = append(scopes, watchPatternPrefix(pattern, opts.plan.catalog.home))
					}
				}
				for scope := binding.context; scope != nil; scope = scope.parent {
					if scope.spec.Resolver == nil {
						for _, pattern := range scope.spec.Paths {
							scopes = append(scopes, watchPatternPrefix(pattern, opts.plan.catalog.home))
						}
					}
					if scope.spec.Mode == "replace" {
						break
					}
				}
			}
		}
	}
	var result []string
	for _, scope := range scopes {
		if scope == "" {
			continue
		}
		absolute, err := filepath.Abs(scope)
		if err == nil {
			result = append(result, absolute)
			// FSEvents reports physical paths. Resolve existing ancestors even
			// when the final source directory has not been created yet.
			ancestor, suffix := absolute, ""
			for {
				if resolved, err := filepath.EvalSymlinks(ancestor); err == nil {
					result = append(result, filepath.Join(resolved, suffix))
					break
				}
				parent := filepath.Dir(ancestor)
				if parent == ancestor {
					break
				}
				suffix = filepath.Join(filepath.Base(ancestor), suffix)
				ancestor = parent
			}
		}
	}
	sort.Strings(result)
	return slices.Compact(result)
}

func watchPatternPrefix(pattern, home string) string {
	if pattern == "~" {
		pattern = home
	} else if strings.HasPrefix(pattern, "~/") {
		pattern = filepath.Join(escapeGlobPath(home), strings.TrimPrefix(pattern, "~/"))
	}
	var prefix strings.Builder
	escaped := false
	for _, r := range pattern {
		if escaped {
			prefix.WriteRune(r)
			escaped = false
		} else if r == '\\' {
			escaped = true
		} else if strings.ContainsRune("*?[", r) {
			return filepath.Dir(prefix.String() + "_")
		} else {
			prefix.WriteRune(r)
		}
	}
	return prefix.String()
}

func nativeWatchDirectories(scopes []string) []string {
	var directories []string
	for _, scope := range scopes {
		// Watching the parent also detects root removal and recreation.
		path := filepath.Dir(scope)
		for {
			info, err := os.Stat(path)
			if err == nil && info.IsDir() {
				if resolved, err := filepath.EvalSymlinks(path); err == nil {
					directories = append(directories, resolved)
				}
				break
			}
			parent := filepath.Dir(path)
			if parent == path {
				break
			}
			path = parent
		}
	}
	sort.Strings(directories)
	var result []string
	for _, directory := range directories {
		covered := false
		for _, ancestor := range result {
			if pathWithinDirectory(directory, ancestor) {
				covered = true
				break
			}
		}
		if !covered {
			result = append(result, directory)
		}
	}
	return result
}
