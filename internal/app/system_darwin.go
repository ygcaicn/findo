//go:build darwin && cgo

package app

import (
	"encoding/json"
	"fmt"
	"os"
)

// Native Foundation captures the actual Trash URL for reliable undo.
func systemTrash(paths []string) trashResult {
	requests := make([]nativeMoveRequest, 0, len(paths))
	for _, path := range paths {
		requests = append(requests, nativeMoveRequest{Source: path})
	}
	output, err := nativeFileOperation(requests, false)
	if err != nil {
		return failedBatch(paths, err)
	}
	return decodeTrashResult(paths, output)
}

func decodeTrashResult(paths []string, output []byte) trashResult {
	var records []struct {
		OK        bool   `json:"ok"`
		Error     string `json:"error"`
		TrashPath string `json:"trashPath"`
	}
	if err := json.Unmarshal(output, &records); err != nil {
		return failedBatch(paths, fmt.Errorf("无法读取废纸篓操作结果，请重新扫描核实：%w", err))
	}
	if len(records) != len(paths) {
		return failedBatch(paths, fmt.Errorf("废纸篓操作结果不完整，请重新扫描核实"))
	}
	result := trashResult{trashPaths: make(map[string]string)}
	for index, record := range records {
		if record.OK {
			result.removed = append(result.removed, paths[index])
			result.trashPaths[paths[index]] = record.TrashPath
		} else {
			detail := record.Error
			if detail == "" {
				detail = "系统未能移入废纸篓"
			}
			result.failures = append(result.failures, fileFailure{paths[index], fmt.Errorf("%s", detail)})
		}
	}
	return result
}

func failedBatch(paths []string, err error) trashResult {
	var result trashResult
	for _, path := range paths {
		result.failures = append(result.failures, fileFailure{path, err})
	}
	return result
}

func systemRestore(items []trashedFile) restoreResult {
	requests := make([]nativeMoveRequest, 0, len(items))
	for _, item := range items {
		requests = append(requests, nativeMoveRequest{Source: item.trashPath, Destination: item.path})
	}
	output, err := nativeFileOperation(requests, true)
	var records []struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err == nil {
		err = json.Unmarshal(output, &records)
	}
	if err == nil && len(records) != len(items) {
		err = fmt.Errorf("恢复结果不完整，请检查原位置和废纸篓")
	}
	var result restoreResult
	for i, item := range items {
		if err != nil {
			result.failures = append(result.failures, restoreFailure{item, err})
			continue
		}
		if !records[i].OK {
			result.failures = append(result.failures, restoreFailure{item, fmt.Errorf("%s", records[i].Error)})
			continue
		}
		result.items = append(result.items, item)
		if info, statErr := os.Lstat(item.path); statErr == nil && info.Mode().IsRegular() {
			result.restored = append(result.restored, fileEntry{path: item.path, name: info.Name(), size: info.Size(), modified: info.ModTime(), info: info})
		}
	}
	return result
}
