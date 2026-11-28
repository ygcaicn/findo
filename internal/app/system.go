package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type fileFailure struct {
	path string
	err  error
}

type trashResult struct {
	removed    []string
	missing    []string
	failures   []fileFailure
	sizes      map[string]int64
	trashPaths map[string]string
	items      []movedFile
}

func (failure fileFailure) isMissing() bool {
	// The source can disappear before validation or during the native move.
	// Lstat also keeps dangling symlinks distinct from missing files.
	_, err := os.Lstat(failure.path)
	return os.IsNotExist(failure.err) || os.IsNotExist(err)
}

func (r *trashResult) addFailure(failure fileFailure) {
	if failure.isMissing() {
		r.missing = append(r.missing, failure.path)
	} else {
		r.failures = append(r.failures, failure)
	}
}

func validateForMove(entry fileEntry) (os.FileInfo, error) {
	current, err := os.Lstat(entry.path)
	if err != nil {
		return nil, err
	}
	if entry.info == nil || (!current.Mode().IsRegular() && !current.IsDir()) ||
		current.IsDir() != entry.info.IsDir() || !sameFileInfo(entry.info, current) {
		return nil, fmt.Errorf("%s", tr("文件已被替换或类型已变化，请按 r 重新扫描"))
	}
	return current, nil
}

func moveEntrySize(entry fileEntry, info os.FileInfo) (int64, error) {
	if !info.IsDir() {
		return info.Size(), nil
	}
	size, _, err := measureDirectory(context.Background(), entry.path)
	if err == nil {
		_, err = validateForMove(entry)
	}
	return size, err
}

func moveToTrash(files []fileEntry) trashResult {
	return moveToTrashWithHooks(files, nil)
}

func moveToTrashWithHooks(files []fileEntry, hooks *ruleHookEngine) trashResult {
	return trashFiles(files, hooks, systemTrash)
}

func trashFiles(files []fileEntry, hooks *ruleHookEngine, sink func([]string) trashResult) trashResult {
	result := trashResult{sizes: make(map[string]int64)}
	// Limit argv size and validate each batch immediately before moving it.
	for start := 0; start < len(files); {
		end := min(start+100, len(files))
		// Hooked targets execute individually; ordinary targets retain batching.
		if len(hooks.records(files[start])) > 0 {
			end = start + 1
		} else {
			for i := start + 1; i < end; i++ {
				if len(hooks.records(files[i])) > 0 {
					end = i
					break
				}
			}
		}
		candidates := files[start:end]
		start = end
		var paths []string
		sizes := make(map[string]int64)
		entries := make(map[string]fileEntry)
		undoHooks := make(map[string][]trashHookRecord)
		for _, entry := range candidates {
			info, err := validateForMove(entry)
			if err != nil {
				result.addFailure(fileFailure{entry.path, err})
				continue
			}
			size, err := moveEntrySize(entry, info)
			if err != nil {
				result.addFailure(fileFailure{entry.path, err})
				continue
			}
			if records := hooks.records(entry); len(records) > 0 {
				entry.size = size
				undo, err := beforeTrashHooks(context.Background(), entry, records)
				if err == nil {
					info, err = validateForMove(entry)
				}
				if err == nil {
					size, err = moveEntrySize(entry, info)
				}
				if err != nil {
					result.failures = append(result.failures, fileFailure{entry.path, hookStorageError(err, undo)})
					continue
				}
				undoHooks[entry.path] = undo
			}
			paths = append(paths, entry.path)
			sizes[entry.path] = size
			entries[entry.path] = entry
		}
		if len(paths) == 0 {
			continue
		}
		valid := paths[:0]
		for _, path := range paths {
			if _, err := validateForMove(entries[path]); err != nil {
				result.addFailure(fileFailure{path, err})
			} else {
				valid = append(valid, path)
			}
		}
		if len(valid) == 0 {
			continue
		}
		batch := sink(valid)
		result.removed = append(result.removed, batch.removed...)
		for _, path := range batch.removed {
			result.sizes[path] = sizes[path]
			if trashPath := batch.trashPaths[path]; trashPath != "" {
				info, _ := os.Lstat(trashPath)
				result.items = append(result.items, movedFile{path: path, storedPath: trashPath, size: sizes[path], info: info, entry: entries[path], hooks: undoHooks[path]})
			}
		}
		for _, failure := range batch.failures {
			if records := undoHooks[failure.path]; len(records) > 0 {
				result.failures = append(result.failures, fileFailure{failure.path, hookStorageError(failure.err, records)})
				continue
			}
			result.addFailure(failure)
		}
	}
	return result
}

func revealFile(path string) error {
	output, err := exec.Command("/usr/bin/open", "-R", path).CombinedOutput()
	return commandError(err, output)
}

func openFile(path string) error {
	output, err := exec.Command("/usr/bin/open", path).CombinedOutput()
	return commandError(err, output)
}

func copyPath(path string) error {
	command := exec.Command("/usr/bin/pbcopy")
	command.Stdin = strings.NewReader(path)
	output, err := command.CombinedOutput()
	return commandError(err, output)
}

func commandError(err error, output []byte) error {
	if err == nil {
		return nil
	}
	if detail := strings.TrimSpace(string(output)); detail != "" {
		return fmt.Errorf("%w：%s", err, detail)
	}
	return err
}
