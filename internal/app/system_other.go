//go:build !darwin || !cgo

package app

import "fmt"

func systemTrash(paths []string) trashResult {
	var result trashResult
	for _, path := range paths {
		result.failures = append(result.failures, fileFailure{path, fmt.Errorf("废纸篓功能需要带 cgo 的 macOS 构建")})
	}
	return result
}

func systemRestore(items []trashedFile) restoreResult {
	var result restoreResult
	for _, item := range items {
		result.failures = append(result.failures, restoreFailure{item, fmt.Errorf("恢复功能需要带 cgo 的 macOS 构建")})
	}
	return result
}
