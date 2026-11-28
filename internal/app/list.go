package app

import (
	"context"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"path/filepath"
	"strings"
	"time"
)

func (m *model) rebuildVisible(focus string) {
	if m.rows != nil {
		m.filterVisible(focus)
		return
	}
	m.refreshFileCache()
	m.filterVisible(focus)
}
func (m *model) refreshFileCache() {
	m.refreshFileCacheWithIndex(false)
}

func (m *model) refreshFileCacheWithIndex(indexReady bool) {
	m.maxMarkWidth = 4
	m.markMode = m.opts.icons
	m.totalBytes = 0
	m.directoryCount = 0
	if m.pathIndex == nil {
		m.pathIndex = make(map[string]int, len(m.files))
	} else if !indexReady {
		clear(m.pathIndex)
	}
	m.orderedKeys = make([]fileSortKey, len(m.files))
	m.orderedMode = m.sort
	type markKey struct {
		icon, category string
		firstBadge     *string
		count          int
		directory      bool
	}
	widths := map[markKey]int{}
	var fallback []fileEntry
	for index := range m.files {
		file := &m.files[index]
		if !indexReady {
			m.pathIndex[file.path] = index
		}
		m.orderedKeys[index] = makeFileSortKey(file, m.sort)
		m.totalBytes += file.size
		directory := file.isDirectory()
		if directory {
			m.directoryCount++
		}
		if !file.presentation.ready {
			fallback = append(fallback, *file)
		}
		view := &file.presentation
		if !view.ready {
			base := basePresentation(*file)
			view = &base
		}
		key := markKey{icon: view.icon, category: view.category, count: len(view.badges), directory: directory}
		if len(view.badges) > 0 {
			key.firstBadge = &view.badges[0]
		}
		width, known := widths[key]
		if !known {
			width = ansi.StringWidth(m.opts.presentation.marks(*file, m.opts.icons))
			widths[key] = width
		}
		m.maxMarkWidth = max(m.maxMarkWidth, width)
	}
	m.fallbackNames = nil
	if m.opts.plan != nil && m.opts.plan.keepChildren {
		directories := map[string]bool{}
		for _, file := range m.files {
			if file.isDirectory() {
				directories[file.path] = true
			}
		}
		m.totalBytes = 0
		for _, file := range m.files {
			if !coveredByDirectory(file.path, directories) {
				m.totalBytes += max(file.size, 0)
			}
		}
	}
	if len(fallback) > 0 {
		m.fallbackNames = directoryDisplayNames(fallback)
		paths := map[string]bool{}
		for _, file := range fallback {
			if !file.isDirectory() {
				paths[file.path] = true
			}
		}
		for path, label := range uniquePathLabels(paths) {
			m.fallbackNames[path] = label
		}
	}
}
func (m *model) filterVisible(focus string) {
	if m.rows != nil {
		filter, err := m.parseListFilter()
		m.searchCompiledQuery, m.searchError = m.query, err
		if err == nil {
			m.searchFilter = filter
			m.viewRequest = true
		}
		return
	}
	if m.pathIndex == nil {
		m.refreshFileCache()
	}
	if m.query != m.searchCompiledQuery {
		catalog := m.opts.catalog
		if catalog == nil {
			catalog, _ = builtinRuleCatalog()
		}
		filter, err := parseSearchWithRules(m.query, catalog, true)
		filter.roots = m.filterRoots()
		m.searchCompiledQuery, m.searchError = m.query, err
		if err == nil {
			m.searchFilter = filter
		}
	}
	m.visible = m.visible[:0]
	if cap(m.visibility) < len(m.files) {
		m.visibility = make([]bool, len(m.files))
	} else {
		m.visibility = m.visibility[:len(m.files)]
		clear(m.visibility)
	}
	m.visibleDirectoryCount = 0
	keepChildren := m.opts.plan != nil && m.opts.plan.keepChildren
	if m.searchFilter.match == nil && !keepChildren {
		if cap(m.visible) < len(m.files) {
			m.visible = make([]int, len(m.files))
		} else {
			m.visible = m.visible[:len(m.files)]
		}
		for index := range m.visible {
			m.visible[index], m.visibility[index] = index, true
		}
		m.visibleDirectoryCount = m.directoryCount
		if index, exists := m.pathIndex[focus]; exists {
			m.cursor = index
		}
		m.cursor = max(0, min(m.cursor, len(m.visible)-1))
		m.keepVisible()
		return
	}
	now := time.Now()
	var directories map[string]bool
	if keepChildren {
		directories = map[string]bool{}
		for _, file := range m.files {
			if file.isDirectory() && m.searchFilter.matchesAt(file, now) {
				directories[file.path] = true
			}
		}
	}
	found := -1
	for index, file := range m.files {
		if !m.searchFilter.matchesAt(file, now) || coveredByDirectory(file.path, directories) {
			continue
		}
		if file.path == focus {
			found = len(m.visible)
		}
		if file.isDirectory() {
			m.visibleDirectoryCount++
		}
		m.visibility[index] = true
		m.visible = append(m.visible, index)
	}
	if found >= 0 {
		m.cursor = found
	}
	m.cursor = max(0, min(m.cursor, len(m.visible)-1))
	m.keepVisible()
}

func (m model) filterRoots() []scanTarget {
	if len(m.opts.ruleRoots) > 0 {
		return m.opts.ruleRoots
	}
	if len(m.opts.targets) == 0 && m.opts.root != "" {
		return []scanTarget{{root: m.opts.root, findRoot: m.opts.findRoot}}
	}
	return m.opts.targets
}

func (m model) parseListFilter() (listSearch, error) {
	catalog := m.opts.catalog
	if catalog == nil {
		catalog, _ = builtinRuleCatalog()
	}
	filter, err := parseSearchWithRules(m.query, catalog, true)
	filter.roots = m.filterRoots()
	return filter, err
}

func (m model) pageSize() int { return max(1, m.height-11) }

func (m *model) keepVisible() {
	rows := m.pageSize()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+rows {
		m.offset = m.cursor - rows + 1
	}
	m.offset = max(0, min(m.offset, max(0, m.visibleCount()-rows)))
}

func (m *model) moveCursor(delta int) {
	m.cursor = max(0, min(m.cursor+delta, m.visibleCount()-1))
	m.keepVisible()
}

func (m *model) selectAndMoveCursor(delta int) {
	if m.treeEnabled() {
		start := m.cursor
		m.moveCursor(delta)
		m.treeSelection(min(start, m.cursor), max(start, m.cursor), false)
		return
	}
	if m.rows != nil {
		start := m.cursor
		m.moveCursor(delta)
		if abs(m.cursor-start) > 256 {
			m.requestSelection(min(start, m.cursor), max(start, m.cursor), false)
			return
		}
		for rank := min(start, m.cursor); rank <= max(start, m.cursor); rank++ {
			if file, exists := m.fileAtRank(rank); exists {
				id, _ := m.rowOrder.at(rank)
				if !m.rowSelection.contains(id) {
					m.toggleSQLiteSelection(id, file.size)
				}
			}
		}
		return
	}
	if len(m.visible) == 0 {
		return
	}
	start := m.cursor
	m.moveCursor(delta)
	for row := min(start, m.cursor); row <= max(start, m.cursor); row++ {
		m.selected[m.files[m.visible[row]].path] = true
	}
}

func (m *model) setSort(mode sortMode) {
	if m.rows != nil {
		m.sort = mode
		m.updateScanFilter()
		m.viewRequest = true
		return
	}
	focus := m.focusedPath()
	m.sort = mode
	m.lastClick = mouseClick{}
	m.files = append([]fileEntry(nil), m.files...)
	sortFiles(m.files, m.sort)
	m.rebuildVisible(focus)
	m.updateScanFilter()
}

func (m model) focusedFile() (fileEntry, bool) {
	if m.treeEnabled() && !m.treeRendering {
		return m.fileAtRank(m.cursor)
	}
	if m.rows != nil {
		return m.fileAtRank(m.cursor)
	}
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

func (m model) operationName(path string) string {
	if m.rows != nil {
		if id, err := m.rows.idForPath(context.Background(), path); err == nil {
			if file, err := m.rows.get(context.Background(), id); err == nil && file.isDirectory() {
				return file.displayName()
			}
		}
		return filepath.Base(path)
	}
	for _, entry := range m.files {
		if entry.path == path && entry.isDirectory() {
			return entry.displayName()
		}
	}
	return filepath.Base(path)
}

func (m *model) toggleAllVisible() {
	if m.rows != nil {
		m.requestSelection(0, m.visibleCount()-1, true)
		return
	}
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
	if m.rows != nil {
		if m.selectionCount() == 0 {
			if file, exists := m.focusedFile(); exists {
				return []fileEntry{file}
			}
			return nil
		}
		var files []fileEntry
		m.rowSelection.forEach(func(id uint32) bool {
			if file, err := m.rows.get(context.Background(), id); err == nil {
				files = append(files, file)
			}
			return true
		})
		for path := range m.selected {
			if id, err := m.rows.idForPath(context.Background(), path); err == nil {
				if file, err := m.rows.get(context.Background(), id); err == nil {
					files = append(files, file)
				}
			}
		}
		return files
	}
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
	removed := make(map[string]bool, len(result.removed))
	var bytes int64
	count := 0
	directories := 0
	for _, path := range result.removed {
		removed[path] = true
	}
	paths := append(append([]string(nil), result.removed...), result.missing...)
	for _, file := range m.pruneFiles(paths) {
		if removed[file.path] {
			if file.isDirectory() {
				directories++
			}
			size, ok := result.sizes[file.path]
			if !ok {
				size = file.size
			}
			bytes += size
			count++
		}
	}
	m.trashedCount += count
	m.trashedBytes += bytes
	m.trashedDirectories += directories
	m.pushUndo(result.items)
	m.status = fmt.Sprintf(tr("已移入废纸篓：%s · %s；可在废纸篓中还原"), entryCountLabel(count, directories > 0), formatBytes(bytes))
	m.statusErr = len(result.failures) > 0
	if m.statusErr {
		failure := result.failures[0]
		m.status = fmt.Sprintf(tr("已移入 %d 个，失败 %d 个 · %s：%v"), count, len(result.failures), m.operationName(failure.path), failure.err)
	}
	m.showMissingNotice(result.missing, count)
}

func (m *model) pruneFiles(paths []string) []fileEntry {
	if m.rows != nil {
		return m.pruneSQLite(paths)
	}
	if len(paths) == 0 {
		return nil
	}
	focus := m.focusedPath()
	removed := make(map[string]bool, len(paths))
	for _, path := range paths {
		removed[path] = true
		delete(m.selected, path)
	}
	var pruned []fileEntry
	kept := make([]fileEntry, 0, len(m.files))
	for _, file := range m.files {
		if removed[file.path] {
			pruned = append(pruned, file)
		} else {
			kept = append(kept, file)
		}
	}
	m.files = kept
	m.rebuildVisible(focus)
	return pruned
}

func (m *model) showMissingNotice(missing []string, moved int) {
	m.statusNotice = len(missing) > 0
	if m.statusNotice {
		notice := fmt.Sprintf(tr("%s 不存在，已从列表移除"), filepath.Base(missing[0]))
		if len(missing) > 1 {
			notice = fmt.Sprintf(tr("%d 个文件不存在，已从列表移除"), len(missing))
		}
		if moved == 0 && !m.statusErr {
			m.status = notice
		} else {
			m.status += " · " + notice
		}
	}
}

func (m model) cleanupSummary() string {
	var summary strings.Builder
	fmt.Fprintf(&summary, tr("本次清理：%s，合计 %s（已移入废纸篓）。\n统计为文件逻辑大小，废纸篓中的文件仍占用磁盘空间。"), entryCountLabel(m.trashedCount, m.trashedDirectories > 0), formatBytes(m.trashedBytes))
	if m.collectedCount > 0 {
		directories := m.collectedDirectories > 0
		fmt.Fprintf(&summary, tr("\n收集目录：%s"), safeText(m.collectPath))
		for _, file := range m.collectedFiles {
			directories = directories || file.directory
			fmt.Fprintf(&summary, "\n%s", collectionMessage(file))
		}
		fmt.Fprintf(&summary, tr("\n本次收集：%s，合计 %s。"), entryCountLabel(m.collectedCount, directories), formatBytes(m.collectedBytes))
	}
	return summary.String()
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
