package app

import (
	"context"
	"time"
)

type scanFilterSnapshot struct {
	query  string
	filter listSearch
	mode   sortMode
}
type scanPreviewSnapshot struct {
	store       *sqliteList
	order       *rowOrder
	query       string
	mode        sortMode
	generation  uint64
	bytes       int64
	directories int
}
type scanPreviewCollector struct {
	progress   *listProgress
	writer     *sqliteListWriter
	ctx        context.Context
	generation uint64
	last, next time.Time
	found      int64
	pending    int
	firstBatch int
	index      *indexSession
}

func (m *model) updateScanFilter() {
	progress := m.listProgress
	if m.scanning && m.scanProgress != nil {
		progress = m.scanProgress
	}
	if progress != nil {
		progress.filter.Store(&scanFilterSnapshot{m.query, m.searchFilter, m.sort})
	}
}
func (collector *scanPreviewCollector) append(file fileEntry) error {
	collector.found++
	collector.pending++
	collector.progress.processed.Store(collector.found)
	if collector.last.IsZero() && collector.found < int64(max(1, collector.firstBatch)) {
		return nil
	}
	if !collector.last.IsZero() && time.Now().Before(collector.next) {
		if collector.pending >= 65536 {
			// Bound transaction size independently of the snapshot budget. A fast
			// producer must not force repeated full ordered-ID passes.
			if err := collector.writer.commit(); err != nil {
				return err
			}
			if err := collector.writer.begin(collector.ctx); err != nil {
				return err
			}
			collector.pending = 0
		}
		return nil
	}
	return collector.checkpoint()
}
func (collector *scanPreviewCollector) checkpoint() error {
	started := time.Now()
	writer, progress := collector.writer, collector.progress
	if err := writer.commit(); err != nil {
		return err
	}
	if err := writer.store.refreshStats(collector.ctx); err != nil {
		return err
	}
	if err := writer.store.collapseDirectories(collector.ctx); err != nil {
		return err
	}
	if collector.index != nil && collector.index.kind == indexQuery {
		if err := collector.index.writeQueryStore(collector.ctx, writer.store, false, true); err != nil {
			select {
			case collector.index.errors <- err:
			default:
			}
		}
	}
	current := progress.filter.Load()
	if current != nil {
		progress.phase.Store(1)
		ids, err := writer.store.orderedIDs(collector.ctx, current.mode, current.filter, func(count int) { progress.processed.Store(int64(count)) })
		if err != nil {
			return err
		}
		order := newRowOrder(ids)
		if err := collector.ctx.Err(); err != nil {
			return err
		}
		_, bytes, dirs := writer.store.statistics()
		progress.preview.Store(&scanPreviewSnapshot{store: writer.store, order: order, query: current.query, mode: current.mode, generation: collector.generation, bytes: bytes, directories: dirs})
	}
	if err := writer.begin(collector.ctx); err != nil {
		return err
	}
	progress.phase.Store(0)
	progress.processed.Store(collector.found)
	collector.pending = 0
	collector.last = time.Now()
	// Spend at most roughly a quarter of scanning time on repeated ordered-ID
	// snapshots. Large lists update less often without blocking the UI thread.
	collector.next = collector.last.Add(max(250*time.Millisecond, 3*time.Since(started)))
	return nil
}
func (progress *listProgress) registerScanStore(store *sqliteList) {
	progress.scanMu.Lock()
	defer progress.scanMu.Unlock()
	progress.scanStore = store
	progress.scanClosed = false
	progress.scanAdopted = false
}
func (progress *listProgress) abandonScanStore(store *sqliteList) bool {
	progress.scanMu.Lock()
	defer progress.scanMu.Unlock()
	if progress.scanStore != store || progress.scanAdopted {
		return false
	}
	progress.scanClosed = true
	progress.preview.Store(nil)
	return true
}
func (m *model) closePendingScanStore() {
	if m.scanProgress == nil {
		return
	}
	progress := m.scanProgress
	progress.scanMu.Lock()
	store := progress.scanStore
	if store != nil && store != m.rows {
		progress.scanClosed = true
	} else {
		store = nil
	}
	progress.scanMu.Unlock()
	if store != nil {
		store.Close()
	}
}
func (m *model) applyScanPreview() {
	progress := m.scanProgress
	if !m.scanning || progress == nil {
		return
	}
	snapshot := progress.preview.Load()
	if snapshot == nil || snapshot == m.scanPreview || snapshot.query != m.query || snapshot.mode != m.sort || snapshot.generation != m.liveGeneration {
		return
	}
	// Keep the complete old list during a refresh. Initial scans can publish
	// every prepared snapshot, transferring only compact IDs to the UI.
	if m.loadedPreview && m.rows == nil && snapshot.order.count < m.visibleCount() {
		return
	}
	if m.rows != nil && m.rows != snapshot.store {
		return
	}
	progress.scanMu.Lock()
	if progress.scanClosed {
		progress.scanMu.Unlock()
		return
	}
	progress.scanAdopted = true
	progress.scanMu.Unlock()
	if m.viewCancel != nil {
		m.viewCancel()
		m.viewGeneration++
		m.viewWorking = false
		m.viewPrevious = nil
	}
	focus := m.focusedPath()
	m.scanPreview = snapshot
	if m.rowSelection != nil && m.rowSelection.count > 0 {
		// Directory sizes may have changed behind stable row IDs.
		m.rowSelection.known = false
	}
	m.rows, m.rowOrder = snapshot.store, snapshot.order
	m.appliedQuery, m.appliedSort = snapshot.query, snapshot.mode
	m.files, m.visible, m.pathIndex, m.orderedKeys, m.visibility = nil, nil, nil, nil, nil
	m.totalBytes, m.directoryCount, m.visibleDirectoryCount = snapshot.bytes, snapshot.directories, snapshot.directories
	if m.userNavigated && focus != "" {
		if id, err := m.rows.idForPath(context.Background(), focus); err == nil {
			if rank, ok := m.rowOrder.rank(id); ok {
				m.cursor = rank
			}
		}
	} else {
		m.cursor, m.offset = 0, 0
	}
	m.cursor = max(0, min(m.cursor, m.visibleCount()-1))
	m.keepVisible()
	m.startupCached = true
	m.viewRequest = false
	m.maxMarkWidth, m.markMode = 4, m.opts.icons
}

func (m *model) finishScanProgress() {
	if progress := m.scanProgress; progress != nil {
		progress.preview.Store(nil)
		if m.listProgress == progress {
			m.listProgress = &listProgress{}
		}
		m.scanProgress = nil
	}
	m.scanPreview = nil
}
