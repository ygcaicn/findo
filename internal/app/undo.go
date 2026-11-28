package app

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
)

const maxUndoSteps = 100

type moveKind uint8

const (
	trashMove moveKind = iota
	collectMove
)

type movedFile struct {
	path       string
	storedPath string
	size       int64
	info       fs.FileInfo
	entry      fileEntry
	kind       moveKind
}

type restoreFailure struct {
	item movedFile
	err  error
}

type restoreResult struct {
	restored []fileEntry
	items    []movedFile
	failures []restoreFailure
}

func validateForRestore(item movedFile) error {
	if _, err := os.Lstat(item.path); err == nil {
		return fmt.Errorf("%s", tr("原位置已有同名文件，未覆盖"))
	} else if !os.IsNotExist(err) {
		return err
	}
	info, err := os.Lstat(item.storedPath)
	if err != nil {
		return err
	}
	if item.info == nil || (!info.Mode().IsRegular() && !info.IsDir()) ||
		info.IsDir() != item.info.IsDir() || !sameFileInfo(item.info, info) {
		location := tr("废纸篓")
		if item.kind == collectMove {
			location = tr("收集目录")
		}
		return fmt.Errorf(tr("%s中的条目已被替换或发生变化"), location)
	}
	return os.MkdirAll(filepath.Dir(item.path), 0o755)
}

func restoreFiles(items []movedFile) restoreResult {
	var result restoreResult
	for start := 0; start < len(items); start += 50 {
		var valid []movedFile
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

func (m *model) pushUndo(items []movedFile) {
	if len(items) == 0 || m.activeOperation != nil {
		return
	}
	for len(m.undoJournals) < len(m.undoSteps) {
		m.undoJournals = append(m.undoJournals, nil)
	}
	m.undoSteps = append(m.undoSteps, items)
	m.undoJournals = append(m.undoJournals, nil)
	m.trimUndoSteps()
}

func (m model) undoLastMove() (tea.Model, tea.Cmd) {
	if m.scanning && !m.canInterruptScan() {
		m.status = tr("扫描结束后可以撤回移动")
		return m, nil
	}
	if len(m.undoSteps) == 0 {
		m.status, m.statusErr = tr("没有可撤回的移动；本次运行最多保留 100 步"), false
		return m, nil
	}
	index := len(m.undoSteps) - 1
	if index < len(m.undoJournals) && m.undoJournals[index] != nil {
		journal := m.undoJournals[index]
		command := m.beginRowOperation(trashMove, journal)
		if command != nil || m.activeOperation != nil {
			m.undoSteps = m.undoSteps[:index]
			m.undoJournals = m.undoJournals[:index]
		}
		return m, command
	}
	items := m.undoSteps[len(m.undoSteps)-1]
	m.undoSteps = m.undoSteps[:len(m.undoSteps)-1]
	if len(m.undoJournals) > len(m.undoSteps) {
		m.undoJournals = m.undoJournals[:len(m.undoSteps)]
	}
	m.restoring = true
	m.status, m.statusErr = fmt.Sprintf(tr("正在撤回%s，恢复 %d 项…"), moveKindName(items[0].kind), len(items)), false
	command := m.scheduleFileOperation(func() tea.Msg { return restoreFiles(items) })
	return m, command
}

func (m *model) applyRestoreResult(result restoreResult) {
	m.restoring = false
	if len(result.restored) > 0 && m.rows == nil {
		m.files = append([]fileEntry(nil), m.files...)
	}
	focus := m.focusedPath()
	if len(result.restored) > 0 {
		focus = result.restored[0].path
	}
	if m.rows != nil {
		for _, file := range result.restored {
			if id, err := m.rows.restore(context.Background(), file); err == nil {
				if !m.rowOrder.restore(id) {
					m.viewRequest = true
				}
			} else {
				m.status, m.statusErr = err.Error(), true
			}
		}
		_, m.totalBytes, m.directoryCount = m.rows.statistics()
	} else {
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
	}
	var bytes int64
	collectUndo := false
	for _, item := range result.items {
		bytes += item.size
		if item.kind == collectMove {
			collectUndo = true
			m.collectedCount = max(0, m.collectedCount-1)
			if item.info != nil && item.info.IsDir() {
				m.collectedDirectories = max(0, m.collectedDirectories-1)
			}
			m.collectedBytes = max(0, m.collectedBytes-item.size)
			kept := m.collectedFiles[:0]
			for _, file := range m.collectedFiles {
				if file.source != item.path || file.destination != item.storedPath {
					kept = append(kept, file)
				}
			}
			m.collectedFiles = kept
		} else {
			m.trashedCount = max(0, m.trashedCount-1)
			m.trashedBytes = max(0, m.trashedBytes-item.size)
			if item.info != nil && item.info.IsDir() {
				m.trashedDirectories = max(0, m.trashedDirectories-1)
			}
		}
	}
	var retry []movedFile
	for _, failure := range result.failures {
		retry = append(retry, failure.item)
	}
	m.pushUndo(retry)
	if m.rows == nil {
		sortFiles(m.files, m.sort)
		m.rebuildVisible(focus)
	} else {
		if id, err := m.rows.idForPath(context.Background(), focus); err == nil {
			if rank, exists := m.rowOrder.rank(id); exists {
				m.cursor = rank
			}
		}
		m.keepVisible()
	}
	operation := tr("删除")
	if collectUndo {
		operation = tr("收集")
	}
	m.status = fmt.Sprintf(tr("已撤回%s：%s · %s；剩余 %d 步可撤回"), operation, entryCountLabel(len(result.items), containsDirectories(result.restored)), formatBytes(bytes), len(m.undoSteps))
	m.statusNotice = true
	m.statusErr = len(result.failures) > 0
	if m.statusErr {
		failure := result.failures[0]
		m.status = fmt.Sprintf(tr("已恢复 %d 个，失败 %d 个 · %s：%v；u 可重试"), len(result.items), len(result.failures), filepath.Base(failure.item.path), failure.err)
	}
}

func moveKindName(kind moveKind) string {
	if kind == collectMove {
		return tr("收集")
	}
	return tr("删除")
}
