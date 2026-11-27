package app

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
)

const maxUndoSteps = 100

type trashedFile struct {
	path      string
	trashPath string
	size      int64
	info      fs.FileInfo
}

type restoreFailure struct {
	item trashedFile
	err  error
}

type restoreResult struct {
	restored []fileEntry
	items    []trashedFile
	failures []restoreFailure
}

func validateForRestore(item trashedFile) error {
	if _, err := os.Lstat(item.path); err == nil {
		return fmt.Errorf("原位置已有同名文件，未覆盖")
	} else if !os.IsNotExist(err) {
		return err
	}
	info, err := os.Lstat(item.trashPath)
	if err != nil {
		return err
	}
	if item.info == nil || !info.Mode().IsRegular() || !os.SameFile(item.info, info) {
		return fmt.Errorf("废纸篓中的文件已被替换或发生变化")
	}
	return os.MkdirAll(filepath.Dir(item.path), 0o755)
}

func restoreFiles(items []trashedFile) restoreResult {
	var result restoreResult
	for start := 0; start < len(items); start += 50 {
		var valid []trashedFile
		for _, item := range items[start:min(start+50, len(items))] {
			if err := validateForRestore(item); err != nil {
				result.failures = append(result.failures, restoreFailure{item, err})
			} else {
				valid = append(valid, item)
			}
		}
		if len(valid) == 0 {
			continue
		}
		batch := systemRestore(valid)
		result.restored = append(result.restored, batch.restored...)
		result.items = append(result.items, batch.items...)
		result.failures = append(result.failures, batch.failures...)
	}
	return result
}

func (m *model) pushUndo(items []trashedFile) {
	if len(items) == 0 {
		return
	}
	m.undoSteps = append(m.undoSteps, items)
	if len(m.undoSteps) > maxUndoSteps {
		copy(m.undoSteps, m.undoSteps[len(m.undoSteps)-maxUndoSteps:])
		m.undoSteps = m.undoSteps[:maxUndoSteps]
	}
}

func (m model) undoDelete() (tea.Model, tea.Cmd) {
	if m.scanning {
		m.status = "扫描结束后可以撤回删除"
		return m, nil
	}
	if len(m.undoSteps) == 0 {
		m.status, m.statusErr = "没有可撤回的删除；本次运行最多保留 100 步", false
		return m, nil
	}
	items := m.undoSteps[len(m.undoSteps)-1]
	m.undoSteps = m.undoSteps[:len(m.undoSteps)-1]
	m.restoring = true
	m.status, m.statusErr = fmt.Sprintf("正在恢复 %d 个文件…", len(items)), false
	return m, tea.Batch(func() tea.Msg { return restoreFiles(items) }, tickCommand())
}

func (m *model) applyRestoreResult(result restoreResult) {
	m.restoring = false
	focus := m.focusedPath()
	if len(result.restored) > 0 {
		focus = result.restored[0].path
	}
	present := make(map[string]bool, len(m.files))
	for _, file := range m.files {
		present[file.path] = true
	}
	for _, file := range result.restored {
		if !present[file.path] && m.opts.filter.matches(file.name) {
			m.files = append(m.files, file)
			present[file.path] = true
		}
	}
	var bytes int64
	for _, item := range result.items {
		bytes += item.size
	}
	m.trashedCount = max(0, m.trashedCount-len(result.items))
	m.trashedBytes = max(0, m.trashedBytes-bytes)
	var retry []trashedFile
	for _, failure := range result.failures {
		retry = append(retry, failure.item)
	}
	m.pushUndo(retry)
	sortFiles(m.files, m.sort)
	m.rebuildVisible(focus)
	m.status = fmt.Sprintf("已撤回删除：%d 个文件 · %s；剩余 %d 步可撤回", len(result.items), formatBytes(bytes), len(m.undoSteps))
	m.statusErr = len(result.failures) > 0
	if m.statusErr {
		failure := result.failures[0]
		m.status = fmt.Sprintf("已恢复 %d 个，失败 %d 个 · %s：%v；u 可重试", len(result.items), len(result.failures), filepath.Base(failure.item.path), failure.err)
	}
}
