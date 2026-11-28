package app

import (
	"context"
	"errors"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
)

type liveScanResult struct {
	result     scanResult
	view       *liveListSnapshot
	generation uint64
}

func (m *model) toggleAutoRefresh() tea.Cmd {
	m.opts.autoRefresh = !m.opts.autoRefresh
	m.watchPaused, m.watchRetry = false, false
	m.watchError = nil
	m.watchStatus = ""
	if !m.opts.autoRefresh {
		m.watcher.Close()
		m.watcher = nil
		m.watchPending = fileChanges{}
		m.status, m.statusErr = tr("自动刷新已关闭，按 Shift+R 开启"), false
		return nil
	}
	opts := m.opts
	opts.collectPath = m.collectPath
	m.watcher, m.watchError = newLiveWatcher(opts)
	if m.watchError != nil {
		m.status, m.statusErr = fmt.Sprintf(tr("文件监听失败，按 r 手动刷新：%v"), m.watchError), true
		return nil
	}
	if m.watcher == nil {
		m.status, m.statusErr = tr("当前构建不支持自动刷新，按 r 手动刷新"), true
		return nil
	}
	// Reconcile changes made while watching was disabled, then consume events
	// from the new stream. An active scan or file operation defers this work.
	m.watchPending.Rescan = true
	m.status, m.statusErr = tr("自动刷新已开启，按 Shift+R 关闭"), false
	return tea.Batch(m.watcher.command(), m.startLiveRefresh())
}

func (m model) autoRefreshLabel() string {
	switch {
	case !m.opts.autoRefresh:
		return tr("自动:关[R]")
	case !nativeWatchSupported:
		return tr("自动:不可用[R]")
	case m.watchError != nil:
		return tr("自动:错误[R]")
	case m.watchPaused:
		return tr("自动:暂停[R]")
	default:
		return tr("自动:开[R]")
	}
}

func (m *model) queueFileChanges(paths []string) {
	if m.watcher != nil && len(paths) > 0 {
		m.watchPending.merge(fileChanges{Paths: paths})
	}
}

func (m *model) startLiveRefresh() tea.Cmd {
	if m.watcher == nil || m.watchPaused || m.scanning || m.fileOperationBusy() || m.watchPending.empty() {
		return nil
	}
	if m.opts.index != nil && !m.watchPending.Rescan && len(m.watchPending.Paths) == 0 {
		m.opts.index.advanceCursor(m.watchPending.LastID)
		m.watchPending = fileChanges{}
		return nil
	}
	changes := m.watchPending
	if m.watchRetry {
		changes.Rescan = true
		m.watchRetry = false
	}
	m.watchPending = fileChanges{}
	m.liveChanges = changes
	m.cancelScan()
	m.scanCtx, m.cancelScan = context.WithCancel(context.Background())
	m.scanning, m.liveRefreshing = true, true
	m.liveGeneration++
	snapshot := *m
	return tea.Batch(func() tea.Msg {
		if snapshot.opts.paged {
			result := snapshot.scanPaged(&changes)
			result.generation = snapshot.liveGeneration
			return liveScanResult{result: result, generation: snapshot.liveGeneration}
		}
		if snapshot.opts.plan == nil {
			return snapshot.prepareLiveResult(snapshot.scanCommand()().(scanResult), snapshot.liveGeneration, true)
		}
		var excluded []string
		if snapshot.collectPath != "" {
			excluded = []string{snapshot.collectPath}
		}
		result := snapshot.opts.plan.scanChanged(snapshot.scanCtx, &changes, snapshot.opts.targets, excluded...)
		return snapshot.prepareLiveResult(result, snapshot.liveGeneration, true)
	}, tickCommand())
}

func (m *model) applyLiveScan(result scanResult) {
	if m.liveScanFailed(result) {
		return
	}
	message := m.prepareLiveResult(result, m.liveGeneration, true)
	if !m.liveScanFailed(message.result) {
		m.applyLiveList(message.result, message.view)
	}
}

func (m *model) liveScanFailed(result scanResult) bool {
	if errors.Is(result.err, context.Canceled) {
		m.scanning, m.liveRefreshing = false, false
		m.watchPaused = true
		m.status, m.statusErr = tr("自动刷新已暂停，按 r 重新扫描并恢复"), false
		return true
	}
	// Failed or unreadable ranges must not silently remove known entries.
	if result.err != nil || result.skipped > 0 {
		m.scanning, m.liveRefreshing = false, false
		err := result.err
		if err == nil {
			err = result.firstErr
		}
		m.status, m.statusErr = fmt.Sprintf(tr("自动刷新失败，保留原列表：%v"), err), true
		m.watchRetry = true
		m.watchStatus = m.status
		return true
	}
	return false
}
