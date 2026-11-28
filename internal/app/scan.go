package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

type fileEntry struct {
	treeMatches      []treeMatch
	treeReady        bool
	groupKey         string // View-only; never persisted as a filesystem entry.
	groupSelection   uint8
	groupPreviewPath string
	groupLocation    string
	sizePartial      bool
	foldedPath       string
	foldedName       string
	sortName         string
	ruleKnown        uint64
	ruleMatched      uint64
	presentation     entryPresentation
	rules            []string
	ruleKeys         []string
	covered          int
	path             string
	name             string
	size             int64
	modified         time.Time
	info             fs.FileInfo
	label            string
	project          string
	category         string
	projectTitle     string
}

func (file fileEntry) isDirectory() bool {
	return file.info != nil && file.info.IsDir()
}

func (file fileEntry) displayName() string {
	if file.presentation.ready {
		return file.presentation.name
	}
	if file.label != "" {
		return file.label
	}
	return file.name
}

func containsDirectories(entries []fileEntry) bool {
	for _, entry := range entries {
		if entry.isDirectory() {
			return true
		}
	}
	return false
}

func entryCountLabel(count int, directories bool) string {
	if language() == "en" && count == 1 {
		if directories {
			return "1 item"
		}
		return "1 file"
	}
	if directories {
		return fmt.Sprintf(tr("%d 项"), count)
	}
	return fmt.Sprintf(tr("%d 个文件"), count)
}

type typeFilter []string

type fileFilter struct {
	include typeFilter
	exclude typeFilter
}

type fileMatcher interface {
	matches(name string) bool
}

func (filter fileFilter) matches(name string) bool {
	return filter.include.matches(name) && !(len(filter.exclude) > 0 && filter.exclude.matches(name))
}

func parseTypes(values []string) (typeFilter, error) {
	var result typeFilter
	seen := make(map[string]bool)
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.ToLower(strings.TrimSpace(part))
			if part == "" {
				return nil, fmt.Errorf("%s", tr("文件类型不能为空"))
			}
			if part == "*" {
				if !seen[part] {
					seen[part] = true
					result = append(result, part)
				}
				continue
			}
			part = strings.TrimPrefix(part, "*.")
			part = strings.TrimPrefix(part, ".")
			if part == "" || strings.ContainsAny(part, "/\\*?[] \t\r\n") || strings.HasPrefix(part, ".") {
				return nil, fmt.Errorf(tr("无效文件类型：%q；请使用扩展名，例如 mp4 或 tar.gz"), value)
			}
			if !seen[part] {
				seen[part] = true
				result = append(result, part)
			}
		}
	}
	return result, nil
}

func (types typeFilter) matches(name string) bool {
	if len(types) == 0 {
		return true
	}
	name = strings.ToLower(name)
	for _, extension := range types {
		if extension == "*" || strings.HasSuffix(name, "."+extension) {
			return true
		}
	}
	return false
}

type scanResult struct {
	watchErr            error
	selectionState      *rowSelection
	selectionGeneration uint64
	selectionPrepared   bool
	listQuery           string
	listSort            sortMode
	generation          uint64
	store               *sqliteList
	order               *rowOrder
	partial             bool
	materialized        bool
	refreshedRoots      []string
	refreshedPaths      []string
	files               []fileEntry
	bytes               int64
	skipped             int
	firstErr            error
	err                 error
	targets             []scanTarget
}

func (result *scanResult) add(batch scanResult) {
	result.files = append(result.files, batch.files...)
	result.bytes += batch.bytes
	result.skipped += batch.skipped
	if result.firstErr == nil {
		result.firstErr = batch.firstErr
	}
	result.err = errors.Join(result.err, batch.err)
}

// WalkDir never follows symlinks. Unreadable subtrees are counted, not fatal.
func scanDirectory(ctx context.Context, root string, filter fileMatcher) scanResult {
	var result scanResult
	result.err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if path == root {
				return walkErr
			}
			result.recordSkip(walkErr)
			return nil
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || !filter.matches(entry.Name()) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			result.recordSkip(err)
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		info = compactFileInfo(info, entry.Name())
		result.files = append(result.files, fileEntry{
			path: path, name: entry.Name(), size: info.Size(), modified: info.ModTime(), info: info,
		})
		result.bytes += info.Size()
		return nil
	})
	return result
}

func (r *scanResult) recordSkip(err error) {
	r.skipped++
	if r.firstErr == nil {
		r.firstErr = err
	}
}

type sortMode int

const (
	sizeDescending sortMode = iota
	sizeAscending
	nameAscending
	nameDescending
	modifiedDescending
	modifiedAscending
	sortModeCount
)

func (mode sortMode) String() string {
	switch mode {
	case sizeAscending:
		return tr("大小 ↑")
	case nameAscending:
		return tr("名称 A→Z")
	case nameDescending:
		return tr("名称 Z→A")
	case modifiedDescending:
		return tr("修改时间 ↓")
	case modifiedAscending:
		return tr("修改时间 ↑")
	default:
		return tr("大小 ↓")
	}
}

func sortFiles(files []fileEntry, mode sortMode) {
	sortFilesIncremental(files, mode, nil, nil)
}

func (file fileEntry) sizeText() string {
	text := formatBytes(file.size)
	if file.sizePartial && file.size >= 0 {
		text += "+"
	}
	return text
}
