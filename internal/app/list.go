package app

import (
	"fmt"
	"path/filepath"
	"strings"
)

func (m *model) rebuildVisible(focus string) {
	m.visible = m.visible[:0]
	query := strings.ToLower(m.query)
	found := -1
	for index, file := range m.files {
		if query != "" && !strings.Contains(strings.ToLower(file.name), query) {
			continue
		}
		if file.path == focus {
			found = len(m.visible)
		}
		m.visible = append(m.visible, index)
	}
	if found >= 0 {
		m.cursor = found
	}
	m.cursor = max(0, min(m.cursor, len(m.visible)-1))
	m.keepVisible()
}

func (m model) pageSize() int { return max(1, m.height-10) }

func (m *model) keepVisible() {
	rows := m.pageSize()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+rows {
		m.offset = m.cursor - rows + 1
	}
	m.offset = max(0, min(m.offset, max(0, len(m.visible)-rows)))
}

func (m *model) moveCursor(delta int) {
	m.cursor = max(0, min(m.cursor+delta, len(m.visible)-1))
	m.keepVisible()
}

func (m *model) setSort(mode sortMode) {
	focus := m.focusedPath()
	m.sort = mode
	m.lastClick = mouseClick{}
	sortFiles(m.files, m.sort)
	m.rebuildVisible(focus)
}

func (m model) focusedFile() (fileEntry, bool) {
	if m.cursor < 0 || m.cursor >= len(m.visible) {
		return fileEntry{}, false
	}
	return m.files[m.visible[m.cursor]], true
}

func (m model) focusedPath() string {
	if file, ok := m.focusedFile(); ok {
		return file.path
	}
	return ""
}

func (m *model) toggleAllVisible() {
	all := len(m.visible) > 0
	for _, index := range m.visible {
		if !m.selected[m.files[index].path] {
			all = false
			break
		}
	}
	for _, index := range m.visible {
		path := m.files[index].path
		if all {
			delete(m.selected, path)
		} else {
			m.selected[path] = true
		}
	}
}

func (m model) trashTargets() []fileEntry {
	var result []fileEntry
	if len(m.selected) > 0 {
		for _, file := range m.files {
			if m.selected[file.path] {
				result = append(result, file)
			}
		}
	} else if file, ok := m.focusedFile(); ok {
		result = append(result, file)
	}
	return result
}

func (m *model) applyTrashResult(result trashResult) {
	m.trashing = false
	focus := m.focusedPath()
	removed := make(map[string]bool, len(result.removed))
	var bytes int64
	count := 0
	for _, path := range result.removed {
		removed[path] = true
		delete(m.selected, path)
	}
	kept := m.files[:0]
	for _, file := range m.files {
		if removed[file.path] {
			size, ok := result.sizes[file.path]
			if !ok {
				size = file.size
			}
			bytes += size
			count++
		} else {
			kept = append(kept, file)
		}
	}
	m.files = kept
	m.trashedCount += count
	m.trashedBytes += bytes
	m.pushUndo(result.items)
	m.rebuildVisible(focus)
	m.status = fmt.Sprintf("已移入废纸篓：%d 个文件 · %s；可在废纸篓中还原", count, formatBytes(bytes))
	m.statusErr = len(result.failures) > 0
	if m.statusErr {
		failure := result.failures[0]
		m.status = fmt.Sprintf("已移入 %d 个，失败 %d 个 · %s：%v", count, len(result.failures), filepath.Base(failure.path), failure.err)
	}
}

func (m model) cleanupSummary() string {
	return fmt.Sprintf("本次清理：%d 个文件，合计 %s（已移入废纸篓）。\n统计为文件逻辑大小，废纸篓中的文件仍占用磁盘空间。", m.trashedCount, formatBytes(m.trashedBytes))
}
