package app

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

const maxUndoSteps = 100

type moveKind uint8

const (
	trashMove moveKind = iota
	collectMove
)

type movedFile struct {
	hooks       []trashHookRecord
	hookPending bool
	path        string
	storedPath  string
	size        int64
	info        fs.FileInfo
	entry       fileEntry
	kind        moveKind
}

type restoreFailure struct {
	item movedFile
	err  error
}

type restoreResult struct {
	completedHooks []trashHookRecord
	hooksCompleted int
	restored       []fileEntry
	items          []movedFile
	failures       []restoreFailure
}

func validateForRestore(item movedFile) error {
	if _, err := restoreParent(item.path); err != nil {
		return err
	}
	if _, err := restoreParent(item.storedPath); err != nil {
		return err
	}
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
	return nil
}

func restoreFiles(items []movedFile) restoreResult {
	return restoreFilesUsing(items, systemRestore)
}

func restoreFilesUsing(items []movedFile, sink func([]movedFile) restoreResult) restoreResult {
	var result restoreResult
	items = slices.Clone(items)
	slices.SortStableFunc(items, func(a, b movedFile) int { return pathDepth(a.path) - pathDepth(b.path) })
	pending := map[string]bool{}
	for _, item := range items {
		pending[filepath.Clean(item.path)] = true
	}
	for start := 0; start < len(items); {
		end := start + 1
		for end < min(start+50, len(items)) && pathDepth(items[end].path) == pathDepth(items[start].path) {
			end++
		}
		var valid []movedFile
		for _, item := range items[start:end] {
			if item.hookPending || restoredAlready(item) {
				delete(pending, filepath.Clean(item.path))
				if item.kind == trashMove && len(item.hooks) > 0 {
					result.completedHooks = append(result.completedHooks, item.hooks...)
					item.hookPending = true
					if err := afterUndoTrashHooks(&item); err != nil {
						result.failures = append(result.failures, restoreFailure{item, err})
					} else {
						result.hooksCompleted++
					}
				}
				continue
			}
			err := validateForRestore(item)
			for parent := filepath.Dir(item.path); err == nil && parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
				if pending[parent] {
					err = fmt.Errorf("parent restore has not succeeded: %s", parent)
				}
			}
			if err != nil {
				result.failures = append(result.failures, restoreFailure{item, err})
			} else {
				valid = append(valid, item)
			}
		}
		start = end
		if len(valid) == 0 {
			continue
		}
		batch := sink(valid)
		for _, item := range batch.items {
			delete(pending, filepath.Clean(item.path))
		}
		result.restored = append(result.restored, batch.restored...)
		result.items = append(result.items, batch.items...)
		result.failures = append(result.failures, batch.failures...)
		for _, item := range batch.items {
			if item.kind != trashMove || len(item.hooks) == 0 {
				continue
			}
			item.hookPending = true
			// Native cross-volume restore may have assigned a new identity.
			item.info = nil
			for _, file := range batch.restored {
				if file.path == item.path {
					item.info, item.entry = file.info, file
					break
				}
			}
			if err := afterUndoTrashHooks(&item); err != nil {
				result.failures = append(result.failures, restoreFailure{item, err})
			} else {
				result.hooksCompleted++
			}
		}
	}
	return result
}

func restoredAlready(item movedFile) bool {
	if _, err := restoreParent(item.path); err != nil {
		return false
	}
	if _, err := restoreParent(item.storedPath); err != nil {
		return false
	}
	if _, err := os.Lstat(item.storedPath); !os.IsNotExist(err) {
		return false
	}
	info, err := os.Lstat(item.path)
	return err == nil && sameFileInfo(item.info, info)
}

func pathDepth(path string) int {
	return strings.Count(filepath.Clean(path), string(filepath.Separator))
}

// Validation never creates directories. Parent creation is a separate step,
// after stored identity and pending ancestor restores have been checked.
func restoreParent(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("invalid restore path %q", path)
	}
	parent := filepath.Dir(restoreSystemPath(path))
	var ancestors []string
	for current := parent; current != filepath.Dir(current); current = filepath.Dir(current) {
		ancestors = append(ancestors, current)
	}
	for i := len(ancestors) - 1; i >= 0; i-- {
		current := ancestors[i]
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			continue
		}

		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("restore parent is not a real directory: %s", current)
		}
	}
	return parent, nil
}

// Resolve only macOS's fixed system aliases, never arbitrary symlink parents.
func restoreSystemPath(path string) string {
	if runtime.GOOS == "darwin" {
		for _, prefix := range []string{"/var", "/tmp", "/etc"} {
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				if target, err := os.Readlink(prefix); err == nil && (target == "private"+prefix || target == "/private"+prefix) {
					return "/private" + path
				}
			}
		}
	}
	return path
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
		m.status, m.statusErr = tr("没有可撤回的移动；最多保留最近 100 步"), false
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
	if m.treeEnabled() && len(result.restored) > 0 {
		m.treeDirty = true
		m.viewRequest = true
	}
	m.restoring = false
	if m.activeOperation == nil {
		discardCompletedHookStorage(result.items)
		discardCompletedHookStorage([]movedFile{{hooks: result.completedHooks}})
		for _, failure := range result.failures {
			discardCompletedHookStorage([]movedFile{failure.item})
		}
	}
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
	if len(result.items) == 0 && result.hooksCompleted > 0 {
		m.status = fmt.Sprintf(tr("撤回后的 hook 已完成：%d 项"), result.hooksCompleted)
	}
	m.statusErr = len(result.failures) > 0
	if m.statusErr {
		failure := result.failures[0]
		m.status = fmt.Sprintf(tr("已恢复 %d 个，失败 %d 个 · %s：%v；u 可重试"), len(result.items), len(result.failures), filepath.Base(failure.item.path), failure.err)
		hookFailures := 0
		for _, failure := range result.failures {
			if failure.item.hookPending {
				hookFailures++
			}
		}
		if hookFailures > 0 {
			m.status = fmt.Sprintf(tr("已恢复 %d 项，文件失败 %d 项，恢复 hook 失败 %d 项 · %s：%v；u 可重试"), len(result.items), len(result.failures)-hookFailures, hookFailures, filepath.Base(failure.item.path), failure.err)
		}
	}
}

func moveKindName(kind moveKind) string {
	if kind == collectMove {
		return tr("收集")
	}
	return tr("删除")
}
