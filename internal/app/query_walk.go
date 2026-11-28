package app

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Pure file queries have a complete Go evaluator. Reject names/paths before
// stat, then run the same full predicate after metadata and rule annotation.
// Native flags/predicates continue to use /usr/bin/find.
type scanFileJob struct {
	entry fs.DirEntry
	file  fileEntry
}
type scanFileResult struct {
	file fileEntry
	err  error
}

func scanQueryFiles(ctx context.Context, root string, node *searchNode, excluded []string, consume func(fileEntry), pruners ...func(string) bool) scanResult {
	workers := min(8, max(1, runtime.GOMAXPROCS(0)))
	jobs := make(chan scanFileJob, 128)
	results := make(chan scanFileResult, 128)
	walked := make(chan scanResult, 1)
	var group sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				info, err := job.entry.Info()
				if err != nil {
					if !os.IsNotExist(err) {
						select {
						case results <- scanFileResult{err: err}:
						case <-ctx.Done():
							return
						}
					}
					continue
				}
				if !info.Mode().IsRegular() {
					continue
				}
				info = compactFileInfo(info, job.file.name)
				job.file.info, job.file.size, job.file.modified = info, info.Size(), info.ModTime()
				select {
				case results <- scanFileResult{file: job.file}:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() { group.Wait(); close(results) }()
	go func() {
		var result scanResult
		result.err = walkQueryRoot(ctx, root, func(path string, entry fs.DirEntry, walkErr error) error {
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
			if entry.IsDir() {
				for _, prune := range pruners {
					if prune(path) {
						return fs.SkipDir
					}
				}
				for _, directory := range excluded {
					if directory != root && pathWithinDirectory(directory, root) && pathWithinDirectory(path, directory) {
						return fs.SkipDir
					}
				}
				return nil
			}
			if entry.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			file := fileEntry{name: entry.Name(), foldedName: strings.ToLower(entry.Name())}
			if match, _ := cheapFileMatch(node, searchEntry{file: file}, false); !match {
				return nil
			}
			file.path = path
			file.foldedPath = strings.ToLower(path)
			if match, _ := cheapFileMatch(node, searchEntry{full: path, folded: file.foldedPath, file: file}, true); !match {
				return nil
			}
			select {
			case jobs <- scanFileJob{entry: entry, file: file}:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		close(jobs)
		walked <- result
	}()
	var result scanResult
	for item := range results {
		if item.err != nil {
			result.recordSkip(item.err)
		} else {
			consume(item.file)
		}
	}
	walkResult := <-walked
	result.err = walkResult.err
	if ctx.Err() != nil {
		result.err = ctx.Err()
	}
	result.skipped += walkResult.skipped
	if result.firstErr == nil {
		result.firstErr = walkResult.firstErr
	}
	return result
}

// The second result means the answer is exact without metadata. An unknown
// term is a necessary true, and can never be used to reject through NOT.
func cheapFileMatch(node *searchNode, entry searchEntry, paths bool) (bool, bool) {
	if node == nil {
		return true, true
	}
	switch node.kind {
	case searchOpen:
		exact := true
		for _, child := range node.children {
			match, known := cheapFileMatch(child, entry, paths)
			if !match && known {
				return false, true
			}
			exact = exact && known
		}
		return true, exact
	case searchOr:
		unknown := false
		for _, child := range node.children {
			match, known := cheapFileMatch(child, entry, paths)
			if match && known {
				return true, true
			}
			unknown = unknown || !known
		}
		if unknown {
			return true, false
		}
		return false, true
	case searchNot:
		match, known := cheapFileMatch(node.children[0], entry, paths)
		if !known {
			return true, false
		}
		return !match, true
	}
	switch node.token.mode {
	case "", "match", "imath", "ipath", "path", "re", "regex":
		if !paths {
			return true, false
		}
		return node.match(entry), true
	case "name", "iname":
		return node.match(entry), true
	case "type":
		value := strings.ToLower(node.token.value)
		return value == "f", true
	case "rule":
		binding := node.binding
		if binding == nil {
			return true, false
		}
		if binding.guard {
			if binding.guardKind == "directory" {
				return false, true
			}
			if binding.skipRoot {
				return true, true
			}
			return true, false
		}
		if binding.rule.Entry == "directory" {
			return false, true
		}
		match := binding.include.matches(entry.file.foldedName) && !binding.exclude.matches(entry.file.foldedName)
		if !match {
			return false, true
		}
		if binding.rule.Scope == "roots" {
			if containsString(binding.rule.Paths, ".") {
				return true, true
			}
			return true, false
		}
		if !paths {
			return true, false
		}
		for _, pattern := range binding.paths {
			if pattern.MatchString(entry.full) {
				return true, true
			}
		}
		return false, true
	default:
		return true, false
	}
}

// Read directory entries in batches without sorting: the result is sorted only
// once by the selected list order. Keep at most one directory handle open.
func walkQueryRoot(ctx context.Context, root string, visit fs.WalkDirFunc) error {
	info, err := os.Lstat(root)
	if err != nil {
		return visit(root, nil, err)
	}
	entry := fs.FileInfoToDirEntry(info)
	if err := visit(root, entry, nil); err != nil {
		if err == fs.SkipDir || err == fs.SkipAll {
			return nil
		}
		return err
	}
	if !entry.IsDir() {
		return nil
	}
	queue := []string{root}
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		directory := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		file, err := os.Open(directory)
		if err != nil {
			if err := visit(directory, nil, err); err != nil && err != fs.SkipDir {
				return err
			}
			continue
		}
		for {
			entries, readErr := file.ReadDir(256)
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					_ = file.Close()
					return err
				}
				path := directory + string(filepath.Separator) + entry.Name()
				if directory == string(filepath.Separator) {
					path = directory + entry.Name()
				}
				if err := visit(path, entry, nil); err != nil {
					if err == fs.SkipDir {
						continue
					}
					_ = file.Close()
					if err == fs.SkipAll {
						return nil
					}
					return err
				}
				if entry.IsDir() {
					queue = append(queue, path)
				}
			}
			if readErr != nil {
				_ = file.Close()
				if readErr != io.EOF {
					if err := visit(directory, nil, readErr); err != nil && err != fs.SkipDir {
						return err
					}
				}
				break
			}
		}
	}
	return nil
}
