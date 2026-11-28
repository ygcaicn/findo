package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type listProgress struct {
	processed               atomic.Int64
	phase                   atomic.Int32
	preview                 atomic.Pointer[scanPreviewSnapshot]
	filter                  atomic.Pointer[scanFilterSnapshot]
	scanMu                  sync.Mutex
	scanStore               *sqliteList
	scanAdopted, scanClosed bool
}
type sqliteViewStats struct {
	total, visible, rank int
	selected             int
	selectedBytes        int64
	selectedVisible      int
	selectedBytesKnown   bool
}

func (m model) visibleCount() int {
	if m.treeEnabled() && !m.treeRendering {
		if m.tree == nil {
			return 0
		}
		return len(m.tree.refs)
	}
	if m.rowOrder != nil {
		return m.rowOrder.count
	}
	return len(m.visible)
}
func (m model) totalCount() int {
	if m.treeEnabled() && !m.treeRendering {
		if m.tree == nil {
			return 0
		}
		return m.tree.total
	}
	if m.rows != nil {
		count, _, _ := m.rows.statistics()
		return count
	}
	return len(m.files)
}
func (m model) fileAtRank(rank int) (fileEntry, bool) {
	if m.treeEnabled() && !m.treeRendering {
		if m.tree == nil {
			return fileEntry{}, false
		}
		return m.tree.row(rank)
	}
	if m.rows != nil {
		if id, exists := m.rowOrder.at(rank); exists {
			file, err := m.rows.get(context.Background(), id)
			return file, err == nil
		}
		return fileEntry{}, false
	}
	if rank < 0 || rank >= len(m.visible) {
		return fileEntry{}, false
	}
	return m.files[m.visible[rank]], true
}

func (m model) scanPaged(changes *fileChanges) scanResult {
	reuse := changes != nil && !changes.Rescan && m.rows != nil && m.opts.index == nil && !m.treeEnabled()
	store := m.rows
	var err error
	if !reuse {
		store, err = openSQLiteList()
		if store != nil {
			store.revealCovered = m.opts.plan != nil && m.opts.plan.keepChildren && m.opts.directories
		}
	}
	if err != nil {
		return scanResult{err: err}
	}
	var writer *sqliteListWriter
	var collector *scanPreviewCollector
	closeFailed := func() {
		if writer != nil {
			writer.tx.Rollback()
			writer.insert.Close()
		}
		if collector != nil && m.opts.index != nil && m.opts.index.kind == indexQuery {
			// Committed scan batches remain useful after cancellation. Incomplete
			// writes preserve an existing complete query snapshot.
			if err := m.opts.index.writeQueryStore(context.Background(), store, false, false); err != nil {
				select {
				case m.opts.index.errors <- err:
				default:
				}
			}
		}
		if session := m.opts.index; session != nil && session.kind == indexQuery {
			session.mu.Lock()
			if session.queryStore == store {
				session.queryStore = nil
			}
			session.mu.Unlock()
		}
		if !reuse && (collector == nil || collector.progress.abandonScanStore(store)) {
			store.Close()
		}
	}
	writer, err = store.writer(m.scanCtx)
	if err != nil {
		closeFailed()
		return scanResult{err: err}
	}
	defer func() {
		if writer.tx != nil {
			writer.tx.Rollback()
		}
		writer.insert.Close()
	}()
	if !reuse && m.rows == nil && m.scanProgress != nil && !m.treeEnabled() {
		collector = &scanPreviewCollector{progress: m.scanProgress, writer: writer, ctx: m.scanCtx, generation: m.liveGeneration, firstBatch: max(1, len(m.files)), index: m.opts.index}
		collector.progress.registerScanStore(store)
		writer.observe = func(file fileEntry) error {
			err := collector.append(file)
			if err != nil {
				m.cancelScan()
			}
			return err
		}
		writer.checkpoint = collector.checkpoint
	}
	if m.treeEnabled() && m.scanProgress != nil {
		writer.observe = func(file fileEntry) error { m.scanProgress.processed.Add(1); return nil }
	}
	if m.collectPath != "" {
		excludeTree := false
		for _, root := range m.opts.targets {
			excludeTree = excludeTree || root.root != m.collectPath && pathWithinDirectory(m.collectPath, root.root)
		}
		writer.omit = func(file fileEntry) bool {
			return filepath.Dir(file.path) == m.collectPath || excludeTree && pathWithinDirectory(file.path, m.collectPath)
		}
	}
	ctx := context.WithValue(m.scanCtx, sqliteSinkKey{}, writer)
	ctx = context.WithValue(ctx, directorySummaryKey{}, !m.opts.autoRefresh)
	if m.loadedPreview && m.opts.index != nil {
		var priorities []string
		for _, file := range m.files {
			if !file.isDirectory() {
				priorities = append(priorities, file.path)
			}
		}
		ctx = context.WithValue(ctx, indexPriorityKey{}, priorities)
	}
	var excluded []string
	if m.collectPath != "" {
		excluded = []string{m.collectPath}
	}
	var result scanResult
	if m.opts.plan != nil {
		queryChanges := changes
		if !reuse {
			queryChanges = nil
		}
		result = m.opts.plan.scanChanged(ctx, queryChanges, m.opts.targets, excluded...)
	} else {
		result = m.scanCommandLegacy()().(scanResult)
		for _, file := range result.files {
			writer.append(file)
		}
	}
	if writer.err != nil {
		result.err = writer.err
	}
	if result.err != nil || reuse && result.skipped > 0 {
		closeFailed()
		return result
	}
	watchOptions := m.opts
	if result.targets != nil {
		watchOptions.targets = result.targets
	}
	watchOptions.collectPath = m.collectPath
	result.watchErr = m.watcher.update(watchOptions)
	if err := writer.finish(ctx); err != nil {
		closeFailed()
		return scanResult{err: err}
	}
	if err := store.collapseDirectories(ctx); err != nil {
		closeFailed()
		return scanResult{err: err}
	}
	if m.opts.plan != nil && m.opts.plan.tree != nil {
		store.revealCovered = true
		if err := buildTreeIndex(ctx, store, m.opts.plan.tree); err != nil {
			closeFailed()
			return scanResult{err: err}
		}
	}
	if session := m.opts.index; session != nil && session.kind == indexQuery && result.skipped == 0 {
		if err := session.saveQueryStore(ctx, store); err != nil {
			closeFailed()
			return scanResult{err: err}
		}
	}
	if m.listProgress != nil {
		m.listProgress.phase.Store(1)
		m.listProgress.processed.Store(0)
	}
	mode, filter, query := m.sort, m.searchFilter, m.query
	if m.scanProgress != nil {
		if current := m.scanProgress.filter.Load(); current != nil {
			mode, filter, query = current.mode, current.filter, current.query
		}
	}
	ids, err := store.orderedIDs(ctx, mode, filter, func(count int) {
		if m.listProgress != nil {
			m.listProgress.processed.Store(int64(count))
			m.listProgress.phase.Store(2)
		}
	})
	if err != nil {
		closeFailed()
		return scanResult{err: err}
	}
	result.files = nil
	result.store = store
	result.order = newRowOrder(ids)
	result.listQuery = query
	result.listSort = mode
	return result
}

func (m *model) applyPagedResult(result scanResult) tea.Cmd {
	if m.rows != nil && m.rows != result.store && m.selectionWorking {
		m.selectionGeneration++
		m.selectionWorking = false
		m.selectionRequest = nil
	}

	if m.rows != nil && m.rows != result.store && m.rowSelection != nil && (!result.selectionPrepared || result.selectionGeneration != m.selectionGeneration) {
		old, next, selected, generation, ctx := m.rows, result.store, m.rowSelection.clone(), m.selectionGeneration, m.scanCtx
		return func() tea.Msg {
			result.selectionState, result.err = transferRowSelection(ctx, old, next, selected)
			result.selectionGeneration = generation
			result.selectionPrepared = true
			return result
		}
	}
	if result.selectionPrepared {
		m.rowSelection = result.selectionState
	}

	if m.viewCancel != nil {
		m.viewCancel()
		m.viewGeneration++
		m.viewWorking = false
		m.viewPrevious = nil
	}
	old := m.rows
	focus := ""
	if old != nil || m.userNavigated || m.loadedPreview {
		focus = m.focusedPath()
	} else {
		m.cursor, m.offset = 0, 0
	}
	if old != nil && old != result.store && m.selectionWorking {
		m.selectionGeneration++
		m.selectionWorking = false
		m.selectionRequest = nil
	}
	m.rows, m.rowOrder = result.store, result.order
	m.appliedQuery, m.appliedSort = result.listQuery, result.listSort
	for path := range m.selected {
		if id, err := m.rows.idForPath(context.Background(), path); err == nil {
			if !m.rowSelection.contains(id) {
				if file, err := m.rows.get(context.Background(), id); err == nil {
					m.toggleSQLiteSelection(id, file.size)
				}
			}
		}
		delete(m.selected, path)
	}
	m.files, m.visible, m.pathIndex, m.orderedKeys, m.visibility = nil, nil, nil, nil, nil
	_, m.totalBytes, m.directoryCount = m.rows.statistics()
	m.visibleDirectoryCount = m.directoryCount
	if focus != "" {
		if id, err := m.rows.idForPath(context.Background(), focus); err == nil {
			if rank, ok := m.rowOrder.rank(id); ok {
				m.cursor = rank
			}
		}
	}
	m.cursor = max(0, min(m.cursor, m.visibleCount()-1))
	m.keepVisible()
	m.scanning, m.liveRefreshing = false, false
	m.startupCached = false
	m.finishScanProgress()
	if result.listQuery != m.query || result.listSort != m.sort {
		m.viewRequest = true
	}
	m.manualRefreshing = false
	m.liveChanges = fileChanges{}
	if !m.statusNotice {
		m.status, m.statusErr = "", false
		if result.skipped > 0 {
			m.status, m.statusErr = fmt.Sprintf(tr("扫描完成 · 跳过 %d 个无法读取的文件或目录：%v"), result.skipped, result.firstErr), true
		}
	}
	if result.watchErr != nil {
		m.watchError = result.watchErr
		m.status, m.statusErr = fmt.Sprintf(tr("文件监听失败，按 r 手动刷新：%v"), result.watchErr), true
	}
	m.maxMarkWidth, m.markMode = 4, m.opts.icons
	if m.treeEnabled() {
		if m.tree != nil {
			copy := *m.tree
			copy.cursor, copy.offset = m.cursor, m.offset
			m.treeRequest = &copy
		}
		m.tree = nil
		m.viewRequest = true
	}
	if result.targets != nil {
		m.opts.targets = result.targets
	}
	if old != nil && old != m.rows {
		return tea.Batch(func() tea.Msg { old.Close(); return nil }, m.saveStartupPreview(), m.startPagedView())
	}
	return tea.Batch(m.saveStartupPreview(), m.startPagedView())
}

func (m model) sqliteView() string {
	frame := m
	frame.rows = nil
	frame.startupCached = false
	frame.rowOrder = nil
	frame.files = nil
	frame.visible = nil
	frame.markMode = ""
	frame.pathIndex = map[string]int{}
	frame.selected = map[string]bool{}
	frame.offset = 0
	frame.cursor = m.cursor - m.offset
	// Only the unfiltered global directory count is known without another query.
	frame.visibleDirectoryCount = m.directoryCount
	frame.sqliteStats = &sqliteViewStats{total: m.totalCount(), visible: m.visibleCount(), rank: m.cursor, selected: m.selectionCount(), selectedVisible: -1, selectedBytesKnown: m.rowSelection == nil || m.rowSelection.known}
	if m.rowSelection != nil {
		frame.sqliteStats.selectedBytes = m.rowSelection.bytes
	}
	for rank := m.offset; rank < min(m.offset+m.pageSize(), m.visibleCount()); rank++ {
		file, exists := m.fileAtRank(rank)
		if !exists {
			continue
		}
		id, _ := m.rowOrder.at(rank)
		if m.rowSelection.contains(id) || m.selected[file.path] {
			frame.selected[file.path] = true
		}
		frame.pathIndex[file.path] = len(frame.files)
		frame.visible = append(frame.visible, len(frame.files))
		frame.files = append(frame.files, file)
	}
	return frame.View()
}

type sqliteRemoval struct {
	id   uint32
	file fileEntry
}

func (m *model) pruneSQLite(paths []string) []fileEntry {
	if m.treeEnabled() {
		m.viewRequest = true
		if len(paths) > 0 {
			m.treeDirty = true
		}
	}
	pruned := make([]fileEntry, 0, len(paths))
	for _, path := range paths {
		id, file, err := m.rows.remove(context.Background(), path)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			m.status, m.statusErr = fmt.Sprintf("%s: %v", path, err), true
			continue
		}
		if m.viewPrevious != nil && m.viewPrevious != m.rowOrder {
			m.viewPrevious.remove(id)
		}
		if rank, exists := m.rowOrder.remove(id); exists && rank < m.cursor && !m.treeEnabled() {
			m.cursor--
		}
		if m.viewWorking {
			m.viewDeleted = append(m.viewDeleted, id)
		}
		if m.rowSelection.contains(id) {
			m.rowSelection.set(id, false)
			if m.rowSelection.known {
				m.rowSelection.bytes -= file.size
			}
		}
		delete(m.selected, path)
		pruned = append(pruned, file)
	}
	_, m.totalBytes, m.directoryCount = m.rows.statistics()
	m.visibleDirectoryCount = m.directoryCount
	m.cursor = max(0, min(m.cursor, m.visibleCount()-1))
	m.keepVisible()
	m.lastClick = mouseClick{}
	return pruned
}

type pagedViewMsg struct {
	generation uint64
	store      *sqliteList
	order      *rowOrder
	err        error
	ids        []uint32
	partial    bool
	stream     <-chan pagedViewMsg
}

func waitPagedBatch(stream <-chan pagedViewMsg) tea.Cmd {
	return func() tea.Msg {
		message, ok := <-stream
		if !ok {
			return nil
		}
		return message
	}
}
func (m *model) startPagedView() tea.Cmd {
	if m.treeEnabled() {
		return m.startTreeView()
	}
	if m.rows == nil || m.fileOperationBusy() || !m.viewRequest || !m.searchDue.IsZero() && time.Now().Before(m.searchDue) {
		return nil
	}
	if m.viewCancel != nil {
		m.viewCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.viewCancel = cancel
	m.viewRequest = false
	m.viewWorking = true
	m.viewPartial = false
	m.viewPrevious = m.rowOrder
	m.viewPreviousQuery, m.viewPreviousSort = m.appliedQuery, m.appliedSort
	m.viewGeneration++
	m.viewDeleted = nil
	m.listProgress = &listProgress{}
	m.listProgress.phase.Store(1)
	generation, store, mode, filter, progress := m.viewGeneration, m.rows, m.sort, m.searchFilter, m.listProgress
	stream := make(chan pagedViewMsg, 2)
	m.viewStream = stream
	return tea.Batch(func() tea.Msg {
		defer close(stream)
		send := func(message pagedViewMsg) error {
			message.generation = generation
			message.store = store
			message.stream = stream
			select {
			case stream <- message:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		_, err := store.streamOrderedIDs(ctx, mode, filter, func(count int) { progress.processed.Store(int64(count)); progress.phase.Store(2) }, func(ids []uint32) error { return send(pagedViewMsg{ids: ids, partial: true}) })
		_ = send(pagedViewMsg{err: err})
		return nil
	}, waitPagedBatch(stream), tickCommand())
}
func (m *model) acceptPagedView(message pagedViewMsg) tea.Cmd {
	if message.generation != m.viewGeneration || message.store != m.rows {
		return nil
	}
	if message.err != nil {
		m.viewWorking = false
		if m.viewPrevious != nil {
			m.rowOrder = m.viewPrevious
			m.appliedQuery, m.appliedSort = m.viewPreviousQuery, m.viewPreviousSort
			m.viewPrevious = nil
			m.cursor = max(0, min(m.cursor, m.visibleCount()-1))
			m.keepVisible()
		}
		if !errors.Is(message.err, context.Canceled) {
			m.status, m.statusErr = message.err.Error(), true
		}
		return nil
	}
	if message.partial {
		if !m.viewPartial {
			m.rowOrder = newRowOrder(nil)
			m.appliedQuery, m.appliedSort = m.query, m.sort
			m.cursor, m.offset = 0, 0
			m.viewPartial = true
		}
		m.rowOrder.appendIDs(message.ids)
		for _, id := range m.viewDeleted {
			m.rowOrder.remove(id)
		}
		m.keepVisible()
		return waitPagedBatch(message.stream)
	}
	m.viewWorking = false
	m.appliedQuery, m.appliedSort = m.query, m.sort
	m.viewPrevious = nil
	if message.order != nil {
		m.rowOrder = message.order
	}
	if !m.viewPartial && message.order == nil {
		m.rowOrder = newRowOrder(nil)
		m.cursor, m.offset = 0, 0
	}
	m.viewDeleted = nil
	m.cursor = max(0, min(m.cursor, m.visibleCount()-1))
	m.keepVisible()
	return tea.Batch(m.syncPreview(), m.saveStartupPreview())
}
