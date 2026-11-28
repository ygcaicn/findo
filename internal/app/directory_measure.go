package app

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Queries without a live watcher only need directory totals, not an inventory
// of every file for applying individual FileEvents later.
type directorySummaryKey struct{}

type directorySize struct {
	size     int64
	modified time.Time
}

func (total *directorySize) add(child directorySize) {
	total.size += child.size
	if child.modified.After(total.modified) {
		total.modified = child.modified
	}
}

func measureDirectoryStream(ctx context.Context, root string, cached map[string]directorySize, emit func(string, directorySize)) (directorySize, error) {
	if err := ctx.Err(); err != nil {
		return directorySize{}, err
	}
	if total, ok := cached[root]; ok {
		return total, nil
	}
	info, err := os.Lstat(root)
	if err != nil {
		return directorySize{}, err
	}
	if !info.IsDir() {
		return directoryFileSize(info), nil
	}
	if _, ignored := ctx.Value(indexIgnoreKey{}).(func(string) bool); !ignored {
		return measureDirectoryNative(ctx, root, cached, emit)
	}
	return measureDirectoryPortable(ctx, root, info, cached, emit)
}

func directoryFileSize(info fs.FileInfo) directorySize {
	if info.Mode()&fs.ModeSymlink != 0 {
		return directorySize{}
	}
	total := directorySize{modified: info.ModTime()}
	if info.Mode().IsRegular() {
		total.size = info.Size()
	}
	return total
}

// Unsorted, streaming totals are also the fallback for platforms without the
// native walker and queries which exclude their own index files.
func measureDirectoryPortable(ctx context.Context, root string, info fs.FileInfo, cached map[string]directorySize, emit func(string, directorySize)) (directorySize, error) {
	if err := ctx.Err(); err != nil {
		return directorySize{}, err
	}
	if total, ok := cached[root]; ok {
		return total, nil
	}
	total := directoryFileSize(info)
	if !info.IsDir() {
		return total, nil
	}
	file, err := os.Open(root)
	if err != nil {
		return directorySize{}, err
	}
	entries, err := file.ReadDir(-1)
	closeErr := file.Close()
	if err != nil {
		return directorySize{}, err
	}
	if closeErr != nil {
		return directorySize{}, closeErr
	}
	ignore, _ := ctx.Value(indexIgnoreKey{}).(func(string) bool)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return directorySize{}, err
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if ignore != nil && ignore(path) {
			continue
		}
		if child, ok := cached[path]; ok && entry.IsDir() {
			total.add(child)
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return directorySize{}, err
		}
		child, err := measureDirectoryPortable(ctx, path, info, cached, emit)
		if err != nil {
			return directorySize{}, err
		}
		total.add(child)
	}
	if emit != nil {
		emit(root, total)
	}
	return total, ctx.Err()
}
