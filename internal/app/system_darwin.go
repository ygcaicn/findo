//go:build darwin && cgo

package app

import (
	"context"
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

func systemMoveFile(source, destination string) error {
	output, err := nativeFileOperation([]nativeMoveRequest{{Source: source, Destination: destination}}, true)
	if err != nil {
		return err
	}
	var records []struct {
		OK     bool   `json:"ok"`
		Exists bool   `json:"exists"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(output, &records); err != nil {
		return fmt.Errorf(tr("无法读取文件移动结果：%w"), err)
	}
	if len(records) != 1 {
		return fmt.Errorf("%s", tr("文件移动结果不完整，请检查原位置和收集目录"))
	}
	if records[0].OK {
		return nil
	}
	if records[0].Exists {
		return fmt.Errorf("%w：%s", os.ErrExist, records[0].Error)
	}
	return fmt.Errorf(tr("移动失败：%s"), records[0].Error)
}

func decodeTrashResult(paths []string, output []byte) trashResult {
	var records []struct {
		OK             bool   `json:"ok"`
		Error          string `json:"error"`
		TrashPath      string `json:"trashPath"`
		TrashPathBytes []byte `json:"trashPathBytes"`
	}
	if err := json.Unmarshal(output, &records); err != nil {
		return failedBatch(paths, fmt.Errorf(tr("无法读取废纸篓操作结果，请重新扫描核实：%w"), err))
	}
	if len(records) != len(paths) {
		return failedBatch(paths, fmt.Errorf("%s", tr("废纸篓操作结果不完整，请重新扫描核实")))
	}
	result := trashResult{trashPaths: make(map[string]string)}
	for index, record := range records {
		if record.OK {
			if len(record.TrashPathBytes) > 0 {
				record.TrashPath = string(record.TrashPathBytes)
			}
			result.removed = append(result.removed, paths[index])
			result.trashPaths[paths[index]] = record.TrashPath
		} else {
			detail := record.Error
			if detail == "" {
				detail = tr("系统未能移入废纸篓")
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

func systemRestore(items []movedFile) restoreResult {
	requests := make([]nativeMoveRequest, 0, len(items))
	for _, item := range items {
		requests = append(requests, nativeMoveRequest{Source: restoreSystemPath(item.storedPath), Destination: restoreSystemPath(item.path), Secure: true})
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
		err = fmt.Errorf("%s", tr("恢复结果不完整，请检查原位置和废纸篓"))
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
		if _, err := restoreParent(item.path); err != nil {
			result.failures = append(result.failures, restoreFailure{item, err})
			continue
		}
		info, statErr := os.Lstat(item.path)
		verified := statErr == nil && sameFileInfo(item.info, info)
		if statErr == nil && item.info != nil && !verified {
			beforeDevice, _, _ := fileIdentity(item.info)
			afterDevice, _, _ := fileIdentity(info)
			// A successful cross-volume move creates a new inode.
			verified = beforeDevice != afterDevice && item.info.Mode() == info.Mode() && (info.IsDir() || item.info.Size() == info.Size())
		}
		if !verified {
			result.failures = append(result.failures, restoreFailure{item, fmt.Errorf("restored identity could not be verified: %s", item.path)})
			continue
		}
		result.items = append(result.items, item)
		if info.Mode().IsRegular() || info.IsDir() {
			entry := item.entry
			entry.path, entry.name, entry.info = item.path, info.Name(), info
			entry.size, entry.modified = info.Size(), info.ModTime()
			if info.IsDir() {
				entry.size = item.size
				if size, modified, err := measureDirectory(context.Background(), item.path); err == nil {
					entry.size, entry.modified = size, modified
				}
			}
			result.restored = append(result.restored, entry)
		}
	}
	return result
}
