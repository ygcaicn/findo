package app

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type refreshScope struct {
	path string
	tree bool
}

func (scope refreshScope) contains(path string) bool {
	return path == scope.path || scope.tree && pathWithinDirectory(path, scope.path)
}

func compactRefreshScopes(scopes []refreshScope) []refreshScope {
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].path == scopes[j].path {
			return scopes[i].tree && !scopes[j].tree
		}
		return scopes[i].path < scopes[j].path
	})
	var result []refreshScope
	for _, scope := range scopes {
		covered := false
		for _, existing := range result {
			if existing.contains(scope.path) {
				covered = true
				break
			}
		}
		if !covered {
			result = append(result, scope)
		}
	}
	return result
}

func (plan *queryPlan) refreshScopes(tasks []queryScan, previous []scanTarget, changes fileChanges) []refreshScope {
	current, old := map[string]bool{}, map[string]bool{}
	for _, task := range tasks {
		current[task.target.root] = true
	}
	for _, target := range previous {
		old[target.root] = true
	}
	var scopes []refreshScope
	for root := range current {
		_, err := os.Lstat(root)
		if !old[root] || os.IsNotExist(err) {
			scopes = append(scopes, refreshScope{root, true})
		}
	}
	for root := range old {
		if !current[root] {
			scopes = append(scopes, refreshScope{root, true})
		}
	}
	for _, path := range changes.Paths {
		flags := changes.Flags[path]
		info, _ := os.Lstat(path)
		directory := flags&watchIsDir != 0 || info != nil && info.IsDir()
		tree := directory && (flags == 0 || flags&(watchCreated|watchRemoved|watchRenamed) != 0)
		// Missing untyped paths can be deleted subtrees. No disk walk is needed
		// to remove their cached descendants.
		if info == nil && flags == 0 {
			tree = true
		}
		scopes = append(scopes, refreshScope{path, tree})
		if dependency := plan.projectDependencyScope(path); dependency != "" {
			scopes = append(scopes, refreshScope{dependency, true})
		}
		for _, task := range tasks {
			if tree && path != task.target.root && pathWithinDirectory(task.target.root, path) {
				scopes = append(scopes, refreshScope{task.target.root, true})
			}
			if !pathWithinDirectory(path, task.target.root) {
				continue
			}
			if task.target.rule.Entry != "directory" && !task.find.includesDirectories() {
				continue
			}
			for ancestor := path; pathWithinDirectory(ancestor, task.target.root); ancestor = filepath.Dir(ancestor) {
				candidate := task.target.rule.Entry != "directory" || task.target.rule.Scope != "project" && ancestor == task.target.root ||
					task.target.rule.Scope == "project" && matchesDirectoryName(task.target.rule.DirectoryNames, filepath.Base(ancestor))
				if candidate {
					scopes = append(scopes, refreshScope{ancestor, false})
				}
				if ancestor == task.target.root || filepath.Dir(ancestor) == ancestor {
					break
				}
			}
		}
	}
	return compactRefreshScopes(scopes)
}

func (plan *queryPlan) projectDependencyScope(path string) string {
	name := filepath.Base(path)
	for _, bindings := range plan.catalog.bindings {
		for _, binding := range bindings {
			if matchesDirectoryName(binding.rule.DirectoryMarkers, name) || matchesDirectoryName(binding.rule.ProjectMarkers, name) {
				return filepath.Dir(path)
			}
			if binding.rule.ProjectPlist != "" && strings.HasSuffix(path, string(filepath.Separator)+binding.rule.ProjectPlist) {
				return strings.TrimSuffix(path, string(filepath.Separator)+binding.rule.ProjectPlist)
			}
		}
	}
	if plan.presentation != nil {
		for _, classifier := range plan.presentation.classifiers {
			project := classifier.spec.Project
			if project == nil {
				continue
			}
			if matchesDirectoryName(project.Markers, name) {
				return filepath.Dir(path)
			}
			if project.NameFrom != nil && strings.HasSuffix(path, string(filepath.Separator)+project.NameFrom.File) {
				return strings.TrimSuffix(path, string(filepath.Separator)+project.NameFrom.File)
			}
		}
	}
	return ""
}

func scopedQueryTasks(tasks []queryScan, scopes []refreshScope) []queryScan {
	var selected []queryScan
	for _, task := range tasks {
		for _, scope := range scopes {
			if pathWithinDirectory(scope.path, task.target.root) {
				task.refresh = append(task.refresh, scope)
			} else if scope.tree && pathWithinDirectory(task.target.root, scope.path) {
				task.refresh = append(task.refresh, refreshScope{task.target.root, true})
			}
		}
		task.refresh = compactRefreshScopes(task.refresh)
		if len(task.refresh) > 0 {
			task.find = task.scopedFind()
			selected = append(selected, task)
		}
	}
	return selected
}

func (task queryScan) scopedFind() findQuery {
	query := task.find
	toLexical := func(path string) string {
		relative, _ := filepath.Rel(task.target.root, path)
		if relative == "." {
			return task.target.findRoot
		}
		return strings.TrimRight(task.target.findRoot, string(filepath.Separator)) + string(filepath.Separator) + relative
	}
	seen := map[string]bool{}
	for _, scope := range task.refresh {
		query.refresh = append(query.refresh, refreshScope{toLexical(scope.path), scope.tree})
		for ancestor := scope.path; pathWithinDirectory(ancestor, task.target.root); ancestor = filepath.Dir(ancestor) {
			lexical := toLexical(ancestor)
			if !seen[lexical] {
				query.descend = append(query.descend, lexical)
				seen[lexical] = true
			}
			if ancestor == task.target.root || filepath.Dir(ancestor) == ancestor {
				break
			}
		}
	}
	return query
}

func mergeLiveResults(previous []fileEntry, result scanResult) []fileEntry {
	if !result.partial || result.materialized {
		return result.files
	}
	// Never append to previous's backing array: it may be held by a preview
	// command or file operation created before this result was delivered.
	merged := make([]fileEntry, 0, len(previous)+len(result.files))
	replacements := make(map[string]int, len(result.files))
	used := make([]bool, len(result.files))
	for index := range result.files {
		replacements[result.files[index].path] = index
	}
	for _, file := range previous {
		if index, exists := replacements[file.path]; exists {
			merged = append(merged, result.files[index])
			used[index] = true
			continue
		}
		keep := true
		for _, root := range result.refreshedRoots {
			if pathWithinDirectory(file.path, root) {
				keep = false
				break
			}
		}
		for _, path := range result.refreshedPaths {
			if file.path == path {
				keep = false
			}
		}
		if keep {
			merged = append(merged, file)
		}
	}
	for index, file := range result.files {
		if !used[index] {
			merged = append(merged, file)
		}
	}
	return merged
}
