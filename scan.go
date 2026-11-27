package main

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type fileEntry struct {
	path     string
	name     string
	size     int64
	modified time.Time
	info     fs.FileInfo
}

type typeFilter []string

type fileFilter struct {
	include typeFilter
	exclude typeFilter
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
				return nil, fmt.Errorf("文件类型不能为空")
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
				return nil, fmt.Errorf("无效文件类型：%q；请使用扩展名，例如 mp4 或 tar.gz", value)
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
	files    []fileEntry
	bytes    int64
	skipped  int
	firstErr error
	err      error
}

// WalkDir never follows symlinks. Unreadable subtrees are counted, not fatal.
func scanDirectory(ctx context.Context, root string, filter fileFilter) scanResult {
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
		return "大小 ↑"
	case nameAscending:
		return "名称 A→Z"
	case nameDescending:
		return "名称 Z→A"
	case modifiedDescending:
		return "修改时间 ↓"
	case modifiedAscending:
		return "修改时间 ↑"
	default:
		return "大小 ↓"
	}
}

func sortFiles(files []fileEntry, mode sortMode) {
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i], files[j]
		switch mode {
		case sizeDescending:
			if a.size != b.size {
				return a.size > b.size
			}
		case sizeAscending:
			if a.size != b.size {
				return a.size < b.size
			}
		case modifiedDescending:
			if !a.modified.Equal(b.modified) {
				return a.modified.After(b.modified)
			}
		case modifiedAscending:
			if !a.modified.Equal(b.modified) {
				return a.modified.Before(b.modified)
			}
		}
		if lowerA, lowerB := strings.ToLower(a.name), strings.ToLower(b.name); lowerA != lowerB {
			if mode == nameDescending {
				return lowerA > lowerB
			}
			return lowerA < lowerB
		}
		return a.path < b.path
	})
}
