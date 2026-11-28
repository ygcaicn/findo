//go:build !darwin || !cgo

package app

import "fmt"

func systemMoveFile(source, destination string) error {
	return fmt.Errorf("%s", tr("收集功能需要带 cgo 的 macOS 构建"))
}

func systemTrash(paths []string) trashResult {
	var result trashResult
	for _, path := range paths {
		result.failures = append(result.failures, fileFailure{path, fmt.Errorf("%s", tr("废纸篓功能需要带 cgo 的 macOS 构建"))})
	}
	return result
}

func systemRestore(items []movedFile) restoreResult {
	var result restoreResult
	for _, item := range items {
		result.failures = append(result.failures, restoreFailure{item, fmt.Errorf("%s", tr("恢复功能需要带 cgo 的 macOS 构建"))})
	}
	return result
}
