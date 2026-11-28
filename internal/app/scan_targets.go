package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type scanTarget struct {
	prune           *searchNode
	pruneExpression string
	root            string
	findRoot        string
	filter          fileFilter
	rule            appRule
	appName         string
}

// Each target retains its own rule. Command-line filters further restrict it.
type fileFilters []fileMatcher

func (filters fileFilters) matches(name string) bool {
	for _, filter := range filters {
		if !filter.matches(name) {
			return false
		}
	}
	return true
}

type anyFileFilters []fileFilter

func (filters anyFileFilters) matches(name string) bool {
	for _, filter := range filters {
		if filter.matches(name) {
			return true
		}
	}
	return false
}

type fileScanKey struct {
	prune    string
	root     string
	findRoot string
}

func fileTargetKey(target scanTarget, query findQuery) fileScanKey {
	key := fileScanKey{root: target.root, prune: target.pruneExpression}
	if query.active() || queryUsesFindPaths(target.prune) {
		key.findRoot = target.findRoot
		if key.findRoot == "" {
			key.findRoot = target.root
		}
	}
	return key
}

func pathWithinDirectory(path, directory string) bool {
	relative, err := filepath.Rel(directory, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func scanTargets(ctx context.Context, targets []scanTarget, query findQuery, filter fileFilter, excluded ...string) scanResult {
	var result scanResult
	seen := make(map[string]bool)
	searchedRoots := make(map[string]bool)
	searchedFiles := make(map[fileScanKey]bool)
	resolvedParents := make(map[string]string)
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			result.err = err
			break
		}
		filters := fileFilters{filter, target.filter}
		var batch scanResult
		if target.rule.Entry == "directory" {
			if query.active() || len(filter.include)+len(filter.exclude) > 0 {
				result.err = errors.Join(result.err, fmt.Errorf("%s", tr("整目录规则请使用列表搜索筛选项目，不能混用 find 或扩展名过滤")))
				break
			}
			if target.rule.Scope == "project" {
				if searchedRoots[target.root] {
					continue
				}
				searchedRoots[target.root] = true
				var group []scanTarget
				for _, candidate := range targets {
					if candidate.root == target.root && candidate.rule.Scope == "project" {
						group = append(group, candidate)
					}
				}
				batch = scanProjectDirectories(ctx, group, excluded...)
			} else {
				file, err := directoryEntry(ctx, target.root, target)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				batch.err = err
				if err == nil {
					batch.files, batch.bytes = []fileEntry{file}, file.size
				}
			}
		} else {
			key := fileTargetKey(target, query)
			if searchedFiles[key] {
				continue
			}
			searchedFiles[key] = true
			var group anyFileFilters
			for _, candidate := range targets {
				if candidate.rule.Entry != "directory" && fileTargetKey(candidate, query) == key {
					group = append(group, candidate.filter)
				}
			}
			filters = fileFilters{filter, group}
			if query.active() {
				batch = scanWithFind(ctx, key.findRoot, query, filters)
			} else {
				batch = scanDirectory(ctx, target.root, filters)
			}
		}
		for _, file := range batch.files {
			key := file.path
			if query.active() {
				parent := filepath.Dir(file.path)
				if resolved, known := resolvedParents[parent]; known {
					key = filepath.Join(resolved, filepath.Base(file.path))
				} else if resolved, err := filepath.EvalSymlinks(parent); err == nil {
					resolvedParents[parent] = resolved
					key = filepath.Join(resolved, filepath.Base(file.path))
				}
			}
			if !seen[key] {
				seen[key] = true
				result.files = append(result.files, file)
				result.bytes += file.size
			}
		}
		result.skipped += batch.skipped
		if result.firstErr == nil {
			result.firstErr = batch.firstErr
		}
		if batch.err != nil {
			result.err = errors.Join(result.err, fmt.Errorf("%s：%w", target.root, batch.err))
		}
	}
	return collapseDirectoryEntries(result)
}
