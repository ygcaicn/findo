package app

import (
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"slices"
)

// Built by a command, then transferred to the UI as one immutable snapshot.
// Input can continue to use the previous snapshot while this is prepared.
type liveListSnapshot struct {
	state      model
	query      string
	sort       sortMode
	filterNode *searchNode
	watchError error
}

func (m model) prepareLiveList(files []fileEntry) *liveListSnapshot {
	state := model{opts: m.opts, files: files, sort: m.sort, query: m.query,
		searchCompiledQuery: m.searchCompiledQuery, searchFilter: m.searchFilter, searchError: m.searchError}
	state.pathIndex = make(map[string]int, len(files))
	previous := m.orderedKeys
	if m.orderedMode != m.sort {
		previous = nil
	}
	sortFilesIncremental(state.files, state.sort, previous, state.pathIndex)
	state.refreshFileCacheWithIndex(true)
	state.filterVisible("")
	return &liveListSnapshot{state: state, query: m.query, sort: m.sort, filterNode: m.searchFilter.node}
}

func (m model) prepareLiveResult(result scanResult, generation uint64, updateWatch bool) liveScanResult {
	message := liveScanResult{result: result, generation: generation}
	if result.err != nil || result.skipped > 0 {
		return message
	}
	files := mergeLiveResults(m.files, result)
	message.view = m.prepareLiveList(files)
	message.result.files = files
	if updateWatch {
		opts := m.opts
		opts.collectPath = m.collectPath
		if result.targets != nil {
			opts.targets = result.targets
		}
		message.view.watchError = m.watcher.update(opts)
	}
	if m.scanCtx != nil && m.scanCtx.Err() != nil {
		message.result.err = m.scanCtx.Err()
		message.view = nil
	}
	return message
}

func (m *model) acceptLiveResult(message liveScanResult) tea.Cmd {
	if message.generation != 0 && message.generation != m.liveGeneration {
		if message.result.store != nil && message.result.store != m.rows {
			return func() tea.Msg { message.result.store.Close(); return nil }
		}
		return nil
	}
	if m.liveScanFailed(message.result) {
		if message.result.store != nil && message.result.store != m.rows {
			return func() tea.Msg { message.result.store.Close(); return nil }
		}
		return nil
	}
	if message.result.store != nil {
		return m.applyPagedResult(message.result)
	}
	view := message.view
	if view == nil || view.query != m.query || view.sort != m.sort || view.filterNode != m.searchFilter.node {
		// A search or sort changed while the worker was running. Rebuild for
		// the latest input in a command, keeping the current UI interactive.
		snapshot := *m
		return func() tea.Msg {
			prepared := snapshot.prepareLiveResult(message.result, message.generation, view == nil)
			if view != nil && prepared.view != nil {
				prepared.view.watchError = view.watchError
			}
			return prepared
		}
	}
	m.applyLiveList(message.result, view)
	return nil
}

func (m *model) applyLiveList(result scanResult, view *liveListSnapshot) {
	focus := m.focusedPath()
	for path := range m.selected {
		old, exists := m.pathIndex[path]
		current, present := view.state.pathIndex[path]
		if !exists || !present || !sameFileInfo(m.files[old].info, view.state.files[current].info) {
			delete(m.selected, path)
		}
	}
	state := &view.state
	m.files, m.pathIndex, m.visible, m.visibility = state.files, state.pathIndex, state.visible, state.visibility
	m.orderedKeys = state.orderedKeys
	m.orderedMode = state.orderedMode
	m.fallbackNames, m.maxMarkWidth, m.markMode = state.fallbackNames, state.maxMarkWidth, state.markMode
	m.totalBytes, m.directoryCount, m.visibleDirectoryCount = state.totalBytes, state.directoryCount, state.visibleDirectoryCount
	m.searchFilter, m.searchCompiledQuery, m.searchError = state.searchFilter, state.searchCompiledQuery, state.searchError
	if index, exists := m.pathIndex[focus]; exists {
		if row, visible := slices.BinarySearch(m.visible, index); visible {
			m.cursor = row
		}
	}
	m.cursor = max(0, min(m.cursor, len(m.visible)-1))
	m.keepVisible()
	m.lastClick = mouseClick{}
	m.scanning, m.liveRefreshing = false, false
	m.liveChanges = fileChanges{}
	if m.status == m.watchStatus && !m.statusNotice {
		m.status, m.statusErr = "", false
	}
	m.watchStatus = ""
	if result.targets != nil {
		m.opts.targets = result.targets
	}
	if view.watchError != nil {
		m.watchError = view.watchError
		m.status, m.statusErr = fmt.Sprintf(tr("文件监听失败，按 r 手动刷新：%v"), view.watchError), true
		m.watchStatus = m.status
	}
}
