package app

import tea "github.com/charmbracelet/bubbletea"

func (m model) canInterruptScan() bool {
	return m.scanning && (m.liveRefreshing || m.manualRefreshing || m.startupCached) && m.totalCount() > 0
}

// Foreground file actions preempt a refresh. Wait only for its cancellation
// acknowledgement, never apply its old rows, then run the filesystem command.
func (m *model) scheduleFileOperation(command tea.Cmd) tea.Cmd {
	if !m.canInterruptScan() {
		return tea.Batch(command, tickCommand())
	}
	m.cancelScan()
	m.pendingFileGeneration = m.liveGeneration
	m.liveGeneration++
	m.watchPending.merge(m.liveChanges)
	m.liveChanges = fileChanges{}
	if m.manualRefreshing {
		m.watchPending.Rescan = true
	}
	m.pendingFileCommand = command
	return nil
}
func (m *model) finishInterruptedScan(generation uint64, store *sqliteList) (tea.Cmd, bool) {
	if m.pendingFileCommand == nil || generation != m.pendingFileGeneration {
		return nil, false
	}
	command := m.pendingFileCommand
	m.pendingFileCommand = nil
	m.finishScanProgress()
	m.scanning, m.liveRefreshing, m.manualRefreshing = false, false, false
	if store != nil && store != m.rows {
		return tea.Batch(command, func() tea.Msg { store.Close(); return nil }), true
	}
	return command, true
}
