package app

import (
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
	failures   []fileFailure
	sizes      map[string]int64
	trashPaths map[string]string
	items      []trashedFile
}

func validateForTrash(entry fileEntry) (os.FileInfo, error) {
	current, err := os.Lstat(entry.path)
	if err != nil {
		return nil, err
	}
	if !current.Mode().IsRegular() || entry.info == nil || !os.SameFile(entry.info, current) {
		return nil, fmt.Errorf("文件已被替换或类型已变化，请按 r 重新扫描")
	}
	return current, nil
}

func moveToTrash(files []fileEntry) trashResult {
	result := trashResult{sizes: make(map[string]int64)}
	// Limit argv size and validate each batch immediately before moving it.
	for start := 0; start < len(files); start += 100 {
		end := min(start+100, len(files))
		var paths []string
		sizes := make(map[string]int64)
		for _, entry := range files[start:end] {
			info, err := validateForTrash(entry)
			if err != nil {
				result.failures = append(result.failures, fileFailure{entry.path, err})
				continue
			}
			paths = append(paths, entry.path)
			sizes[entry.path] = info.Size()
		}
		if len(paths) == 0 {
			continue
		}
		batch := systemTrash(paths)
		result.removed = append(result.removed, batch.removed...)
		for _, path := range batch.removed {
			result.sizes[path] = sizes[path]
			if trashPath := batch.trashPaths[path]; trashPath != "" {
				info, _ := os.Lstat(trashPath)
				result.items = append(result.items, trashedFile{path: path, trashPath: trashPath, size: sizes[path], info: info})
			}
		}
		result.failures = append(result.failures, batch.failures...)
	}
	return result
}

func revealFile(path string) error {
	output, err := exec.Command("/usr/bin/open", "-R", path).CombinedOutput()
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
