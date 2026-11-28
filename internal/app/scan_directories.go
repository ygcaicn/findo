package app

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func measureDirectory(ctx context.Context, root string) (int64, time.Time, error) {
	if session, ok := ctx.Value(directoryMeasurementKey{}).(*directoryMeasurements); ok {
		return session.measure(ctx, root)
	}
	total, err := measureDirectoryStream(ctx, root, nil, nil)
	return total.size, total.modified, err
}

func matchesDirectoryName(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if matched, _ := filepath.Match(pattern, name); matched {
			return true
		}
	}
	return false
}

func hasProjectMarker(directory string, patterns []string) bool {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if matchesDirectoryName(patterns, entry.Name()) {
			return true
		}
	}
	return false
}

func hasDirectoryMarker(directory string, patterns []string) bool {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if matchesDirectoryName(patterns, entry.Name()) {
			if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
				return true
			}
		}
	}
	return false
}

func projectDirectory(path, root string, markers []string) string {
	directory := filepath.Dir(path)
	for current := directory; ; current = filepath.Dir(current) {
		if hasProjectMarker(current, markers) {
			return current
		}
		if current == root || filepath.Dir(current) == current {
			break
		}
	}
	return directory
}

func compactHomePath(path string) string {
	home, err := os.UserHomeDir()
	if err == nil {
		relative, err := filepath.Rel(home, path)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			if relative == "." {
				return "~"
			}
			return filepath.Join("~", relative)
		}
	}
	return path
}

func projectFromPlist(ctx context.Context, path string, rule appRule) string {
	if rule.ProjectPlist == "" || runtime.GOOS != "darwin" {
		return ""
	}
	plist := filepath.Join(path, rule.ProjectPlist)
	if info, err := os.Stat(plist); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	output, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", rule.ProjectKey, "raw", "-o", "-", plist).Output()
	if err != nil {
		return ""
	}
	value := strings.TrimSuffix(string(output), "\n")
	if !filepath.IsAbs(value) {
		return ""
	}
	return value
}

func directoryEntry(ctx context.Context, path string, target scanTarget) (fileEntry, error) {
	file, err := directoryEntryMetadata(ctx, path, target)
	if err != nil {
		return fileEntry{}, err
	}
	file.size, file.modified, err = measureDirectory(ctx, path)
	return file, err
}

// A negative size denotes a directory whose recursive size is still pending.
func directoryEntryMetadata(ctx context.Context, path string, target scanTarget) (fileEntry, error) {
	info, err := scanFileInfo(ctx, path)
	if err != nil {
		return fileEntry{}, err
	}
	if !info.IsDir() {
		return fileEntry{}, fmt.Errorf(tr("目录已被替换：%s"), path)
	}
	file := fileEntry{path: path, name: info.Name(), size: -1, modified: info.ModTime(), info: info, category: target.rule.Name}
	if target.rule.Scope == "project" {
		file.project = projectDirectory(path, target.root, target.rule.ProjectMarkers)
		projectLabel, _ := filepath.Rel(target.root, file.project)
		if projectLabel == "." || projectLabel == "" {
			projectLabel = filepath.Base(file.project)
		} else if projectLabel == ".." || strings.HasPrefix(projectLabel, ".."+string(filepath.Separator)) {
			projectLabel = compactHomePath(file.project)
		}
		relative, _ := filepath.Rel(file.project, path)
		file.label = filepath.Join(projectLabel, relative) + string(filepath.Separator)
	} else if workspace := projectFromPlist(ctx, path, target.rule); workspace != "" {
		file.project = filepath.Dir(workspace)
		projectLabel := compactHomePath(file.project)
		workspaceName := strings.TrimSuffix(filepath.Base(workspace), filepath.Ext(workspace))
		file.projectTitle = workspaceName
		if workspaceName != filepath.Base(file.project) {
			projectLabel += " [" + workspaceName + "]"
		}
		file.label = projectLabel + "/" + target.rule.Name + "/"
	} else {
		file.label = target.appName + "/" + file.name + "/"
	}
	if err := ctx.Err(); err != nil {
		return fileEntry{}, err
	}
	return file, nil
}

func ruleExcludesDirectory(target scanTarget, path string, includeSelf bool) bool {
	current := path
	if !includeSelf {
		current = filepath.Dir(current)
	}
	for {
		if matchesDirectoryName(target.rule.ExcludeAncestors, filepath.Base(current)) ||
			(current != target.root && pathWithinDirectory(current, target.root) && matchesDirectoryName(target.rule.SkipDirs, filepath.Base(current))) {
			return true
		}
		if filepath.Dir(current) == current {
			return false
		}
		current = filepath.Dir(current)
	}
}

func scanProjectDirectories(ctx context.Context, targets []scanTarget, excluded ...string) scanResult {
	return scanProjectDirectoriesFiltered(ctx, targets, nil, excluded...)
}
func scanProjectDirectoriesFiltered(ctx context.Context, targets []scanTarget, allowed map[string]bool, excluded ...string) scanResult {
	return scanProjectDirectoriesFrom(ctx, targets, targets[0].root, true, allowed, excluded...)
}

func scanProjectDirectoriesFrom(ctx context.Context, targets []scanTarget, scanRoot string, recursive bool, allowed map[string]bool, excluded ...string) scanResult {
	var result scanResult
	root := targets[0].root
	result.err = filepath.WalkDir(scanRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if path == scanRoot {
				return walkErr
			}
			result.recordSkip(walkErr)
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		for _, directory := range excluded {
			if directory != root && pathWithinDirectory(directory, root) && pathWithinDirectory(path, directory) {
				return fs.SkipDir
			}
		}
		for _, target := range targets {
			if !matchesDirectoryName(target.rule.DirectoryNames, entry.Name()) ||
				ruleExcludesDirectory(target, path, false) ||
				(len(target.rule.DirectoryMarkers) > 0 && !hasDirectoryMarker(path, target.rule.DirectoryMarkers)) ||
				(target.rule.RequireMarkers && !hasProjectMarker(filepath.Dir(path), target.rule.ProjectMarkers)) {
				continue
			}
			if allowed != nil && !allowed[path] {
				return fs.SkipDir
			}
			file, err := directoryEntry(ctx, path, target)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				result.recordSkip(err)
			} else {
				result.files = append(result.files, file)
				result.bytes += file.size
			}
			return fs.SkipDir
		}
		if path == scanRoot && !recursive {
			return fs.SkipDir
		}
		skip := entry.Name() == ".git" && path != root
		if !skip {
			skip = true
			for _, target := range targets {
				if !ruleExcludesDirectory(target, path, true) {
					skip = false
					break
				}
			}
		}
		if skip {
			return fs.SkipDir
		}
		return nil
	})
	return result
}

func collapseDirectoryEntries(result scanResult) scanResult {
	directories := make(map[string]bool)
	for _, file := range result.files {
		if file.isDirectory() {
			directories[file.path] = true
		}
	}
	if len(directories) == 0 {
		return result
	}
	coveredCounts := map[string]int{}
	for _, file := range result.files {
		outer := ""
		for parent := filepath.Dir(file.path); parent != file.path; parent = filepath.Dir(parent) {
			if directories[parent] {
				outer = parent
			}
			if filepath.Dir(parent) == parent {
				break
			}
		}
		if outer != "" {
			coveredCounts[outer] += 1 + file.covered
		}
	}
	kept := result.files[:0]
	result.bytes = 0
	for _, file := range result.files {
		covered := false
		for parent := filepath.Dir(file.path); ; parent = filepath.Dir(parent) {
			if parent == file.path {
				break
			}
			if directories[parent] {
				covered = true
				break
			}
			if filepath.Dir(parent) == parent {
				break
			}
		}
		if !covered {
			file.covered += coveredCounts[file.path]
			kept = append(kept, file)
			result.bytes += file.size
		}
	}
	result.files = kept
	return result
}

func coveredByDirectory(path string, directories map[string]bool) bool {
	if len(directories) == 0 {
		return false
	}
	for parent := filepath.Dir(path); parent != path; parent = filepath.Dir(parent) {
		if directories[parent] {
			return true
		}
		if filepath.Dir(parent) == parent {
			break
		}
	}
	return false
}
