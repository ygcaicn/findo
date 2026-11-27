//go:build !darwin

package main

import "fmt"

func systemTrash(paths []string) trashResult {
	var result trashResult
	for _, path := range paths {
		result.failures = append(result.failures, fileFailure{path, fmt.Errorf("废纸篓功能需要 macOS")})
	}
	return result
}
