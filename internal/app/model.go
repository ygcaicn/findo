package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type tickMsg time.Time

type actionResult struct {
	message string
	err     error
}

type model struct {
	treeDirty             bool
	tree                  *treeNavigator
	treeRequest           *treeNavigator
	treeRendering         bool
	processUsage          processUsage
	rows                  *sqliteList
	rowOrder              *rowOrder
	rowSelection          *rowSelection
	selectionRequest      *selectionRequest
	selectionGeneration   uint64
	selectionWorking      bool
	sqliteStats           *sqliteViewStats
	listProgress          *listProgress
	viewWorking           bool
	viewRequest           bool
	viewGeneration        uint64
	viewCancel            context.CancelFunc
	viewDeleted           []uint32
	viewStream            <-chan pagedViewMsg
	viewPartial           bool
	viewPrevious          *rowOrder
	appliedQuery          string
	appliedSort           sortMode
	viewPreviousQuery     string
	viewPreviousSort      sortMode
	watcher               *liveWatcher
	watchError            error
	watchPending          fileChanges
	watchPaused           bool
	watchRetry            bool
	watchStatus           string
	liveRefreshing        bool
	liveGeneration        uint64
	liveChanges           fileChanges
	manualRefreshing      bool
	startupCached         bool
	loadedPreview         bool
	userNavigated         bool
	scanPreview           *scanPreviewSnapshot
	scanProgress          *listProgress
	pendingFileCommand    tea.Cmd
	pendingFileGeneration uint64
	totalBytes            int64
	totalBytesPartial     bool
	directoryCount        int
	visibleDirectoryCount int
	pathIndex             map[string]int
	orderedKeys           []fileSortKey
	orderedMode           sortMode
	visibility            []bool
	fallbackNames         map[string]string
	maxMarkWidth          int
	markMode              string
	opts                  options
	files                 []fileEntry
	visible               []int
	selected              map[string]bool
	cursor                int
	navigationCount       int
	offset                int
	width                 int
	height                int
	sort                  sortMode
	query                 string
	querySaved            string
	queryHistory          []string
	historyPosition       int
	historyDraft          string
	searchRevision        uint64
	searchDue             time.Time
	searchCursor          int
	searchCompiledQuery   string
	searchFilter          listSearch
	searchError           error
	searching             bool
	textSelecting         bool
	help                  bool
	scanning              bool
	trashing              bool
	restoring             bool
	collecting            bool
	frame                 int
	status                string
	statusErr             bool
	statusNotice          bool // Keep a file-operation notice through automatic preview updates.
	scanCtx               context.Context
	cancelScan            context.CancelFunc
	preview               *previewController
	previewID             uint64
	previewPath           string
	previewEntry          string
	previewOpen           bool
	previewMode           string
	previewProcess        *previewProcess
	lastClick             mouseClick
	trashedCount          int
	trashedBytes          int64
	trashedDirectories    int
	collectPath           string
	collectedCount        int
	collectedBytes        int64
	collectedFiles        []collectedFile
	undoSteps             [][]movedFile
	undoJournals          []*undoJournal
	activeOperation       *rowOperation
	collectedDirectories  int
}

func newModel(opts options) model {
	if opts.startedAt.IsZero() {
		opts.startedAt = time.Now()
	}
	ctx, cancel := context.WithCancel(context.Background())
	initial := model{
		processUsage: processUsage{sample: readProcessUsage()},
		opts:         opts, selected: make(map[string]bool), width: 100, height: 28,
		scanning: true, scanCtx: ctx, cancelScan: cancel, listProgress: &listProgress{},
		status:      tr("正在递归扫描，Esc 可取消…"),
		preview:     newPreviewController(opts.previewStatePath),
		collectPath: opts.collectPath,
	}
	initial.scanProgress = initial.listProgress
	initial.query = opts.initialQuery
	if initial.query != "" {
		initial.filterVisible("")
	}
	initial.queryHistory = loadQueryHistory(opts.previewStatePath)
	if initial.query != "" {
		initial.rememberQuery()
	}
	if err := initial.loadUndoJournals(); err != nil {
		initial.status, initial.statusErr = err.Error(), true
	}
	if opts.index != nil && opts.paged {
		if preview, files := opts.index.startupPreview(opts); preview != nil && (opts.initialQuery == "" || preview.Query == opts.initialQuery) {
			initial.files, initial.query, initial.sort = files, preview.Query, preview.Sort
			initial.appliedQuery, initial.appliedSort = preview.Query, preview.Sort
			initial.rememberQuery()
			initial.rebuildVisible("")
			initial.startupCached = true
			initial.loadedPreview = true
			initial.status = tr("已加载索引快照 · 后台更新中…")
			initial.sqliteStats = &sqliteViewStats{total: preview.Total, visible: preview.Visible}
			initial.totalBytes = preview.Bytes
			initial.directoryCount = preview.Directories
		}
	}
	initial.updateScanFilter()
	return initial
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.scanCommand(), tickCommand(), m.watcher.command(), m.opts.index.command(), processUsageCommand())
}

func (m model) fileOperationBusy() bool {
	return m.trashing || m.restoring || m.collecting
}

func (m model) scanCommand() tea.Cmd {
	return func() tea.Msg {
		var result scanResult
		if m.opts.paged {
			result = m.scanPaged(nil)
		} else {
			result = m.scanCommandLegacy()().(scanResult)
		}
		result.generation = m.liveGeneration
		return result
	}
}

func (m model) scanCommandLegacy() tea.Cmd {
	collectPath := m.collectPath
	m.scanCtx = context.WithValue(m.scanCtx, directorySummaryKey{}, !m.opts.autoRefresh)
	return func() tea.Msg {
		if err := m.scanCtx.Err(); err != nil {
			return scanResult{err: err}
		}
		if m.opts.plan != nil {
			excluded := []string(nil)
			if collectPath != "" {
				excluded = append(excluded, collectPath)
			}
			return m.opts.plan.scan(m.scanCtx, excluded...)
		}
		targets := m.opts.targets
		if len(m.opts.apps) > 0 {
			presets, err := loadAppPresets(builtinAppPresets)
			if err != nil {
				return scanResult{err: err}
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return scanResult{err: err}
			}
			targets, err = resolveAppTargets(m.opts.apps, presets, home, m.opts.ruleRoots...)
			if err != nil {
				return scanResult{err: err}
			}
		} else if len(targets) == 0 {
			targets = []scanTarget{{root: m.opts.root, findRoot: m.opts.findRoot}}
		}
		var roots []string
		for _, target := range targets {
			roots = append(roots, target.root)
		}
		excluded := []string(nil)
		if collectPath != "" {
			excluded = []string{collectPath}
		}
		result := omitCollectedFiles(scanTargets(m.scanCtx, targets, m.opts.find, m.opts.filter, excluded...), collectPath, roots...)
		if len(m.opts.apps) > 0 {
			result.targets = append([]scanTarget{}, targets...)
		}
		return result
	}
}

func tickCommand() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.lastClick = mouseClick{}
		m.width, m.height = msg.Width, msg.Height
		m.keepVisible()
	case tickMsg:
		m.frame++
		m.applyScanPreview()
		if m.scanning || m.fileOperationBusy() || m.viewWorking {
			return m, tickCommand()
		}
	case processUsageSample:
		m.processUsage.update(msg)
		return m, processUsageCommand()
	case watchChangeMsg:
		// A stopped stream may still have a queued message after R toggles it.
		if m.watcher == nil || msg.watcher != nil && msg.watcher != m.watcher {
			return m, nil
		}
		if msg.err != nil {
			m.watchError = msg.err
			m.watcher.Close()
			m.watcher = nil
			m.status, m.statusErr = fmt.Sprintf(tr("文件监听失败，按 r 手动刷新：%v"), msg.err), true
			break
		}
		m.watchPending.merge(msg.changes)
		refresh := m.startLiveRefresh()
		return m, tea.Batch(m.watcher.command(), refresh)
	case indexSaveMsg:
		m.status, m.statusErr, m.statusNotice = fmt.Sprintf(tr("索引保存失败：%v"), msg.err), true, true
		return m, m.opts.index.command()
	case liveScanResult:
		if command, handled := m.finishInterruptedScan(msg.generation, msg.result.store); handled {
			return m, command
		}
		if command := m.acceptLiveResult(msg); command != nil {
			return m, command
		}
	case searchDebounceMsg:
		if msg.revision != m.searchRevision {
			return m, nil
		}
		m.searchDue = time.Time{}
		return m, m.startPagedView()
	case selectionResult:
		if msg.generation == m.selectionGeneration {
			m.rowSelection = msg.selected
			m.selectionWorking = false
			if msg.err != nil {
				m.status, m.statusErr = msg.err.Error(), true
			}
			if m.treeEnabled() {
				m.viewRequest = true
				return m, m.startPagedView()
			}
		}
		return m, nil
	case treeViewMsg:
		cmd := m.acceptTreeView(msg)
		return m, cmd
	case pagedViewMsg:
		return m, m.acceptPagedView(msg)
	case scanResult:
		if msg.generation != m.liveGeneration && m.pendingFileCommand == nil {
			if msg.store != nil && msg.store != m.rows {
				return m, func() tea.Msg { msg.store.Close(); return nil }
			}
			return m, nil
		}
		if command, handled := m.finishInterruptedScan(msg.generation, msg.store); handled {
			return m, command
		}
		if m.opts.paged && msg.err != nil {
			m.finishScanProgress()
			m.scanning, m.liveRefreshing, m.manualRefreshing = false, false, false
			m.watchPaused = errors.Is(msg.err, context.Canceled)
			m.status, m.statusErr = msg.err.Error(), !m.watchPaused
			if msg.store != nil && msg.store != m.rows {
				return m, func() tea.Msg { msg.store.Close(); return nil }
			}
			return m, nil
		}
		if msg.store != nil {
			command := m.applyPagedResult(msg)
			return m, command
		}
		if (m.opts.plan != nil || len(m.opts.apps) > 0) && msg.targets != nil {
			m.opts.targets = msg.targets
			if len(msg.targets) > 0 {
				m.opts.root, m.opts.findRoot = msg.targets[0].root, msg.targets[0].findRoot
			}
		}
		m.lastClick = mouseClick{}
		focus := m.focusedPath()
		m.scanning = false
		m.manualRefreshing = false
		m.watchPaused = errors.Is(msg.err, context.Canceled)
		m.files = msg.files
		sortFiles(m.files, m.sort)
		present := make(map[string]bool, len(m.files))
		for _, file := range m.files {
			present[file.path] = true
		}
		for path := range m.selected {
			if !present[path] {
				delete(m.selected, path)
			}
		}
		m.rebuildVisible(focus)
		m.statusErr = msg.err != nil || msg.skipped > 0
		switch {
		case errors.Is(msg.err, context.Canceled):
			m.status = fmt.Sprintf(tr("扫描已取消，展示已发现的 %s；r 重新扫描"), entryCountLabel(len(m.files), containsDirectories(m.files)))
		case msg.err != nil:
			m.status = tr("扫描失败：") + msg.err.Error()
		case msg.skipped > 0:
			m.status = fmt.Sprintf(tr("扫描完成 · 跳过 %d 个无法读取的文件或目录：%v"), msg.skipped, msg.firstErr)
		case m.watchError != nil:
			m.status, m.statusErr = fmt.Sprintf(tr("文件监听失败，按 r 手动刷新：%v"), m.watchError), true
		default:
			m.status = ""
		}
		watchOptions := m.opts
		watchOptions.collectPath = m.collectPath
		if err := m.watcher.update(watchOptions); err != nil {
			m.watchError = err
			m.status, m.statusErr = fmt.Sprintf(tr("文件监听失败，按 r 手动刷新：%v"), err), true
		}
	case rowOperationMsg:
		return m, m.acceptRowOperation(msg)
	case trashResult:
		m.lastClick = mouseClick{}
		m.applyTrashResult(msg)
		m.queueFileChanges(append(append([]string(nil), msg.removed...), msg.missing...))
		if m.opts.index != nil {
			for _, item := range msg.items {
				m.queueFileChanges([]string{item.storedPath})
			}
		}
	case restoreResult:
		m.lastClick = mouseClick{}
		m.applyRestoreResult(msg)
		var restored []string
		for _, file := range msg.restored {
			restored = append(restored, file.path)
		}
		m.queueFileChanges(restored)
		if m.opts.index != nil {
			for _, item := range msg.items {
				m.queueFileChanges([]string{item.storedPath})
			}
		}
	case collectResult:
		m.lastClick = mouseClick{}
		m.applyCollectResult(msg)
		changed := append([]string(nil), msg.missing...)
		for _, file := range msg.moved {
			changed = append(changed, file.source)
			if m.opts.index != nil {
				changed = append(changed, file.destination)
			}
		}
		m.queueFileChanges(changed)
	case actionResult:
		m.statusErr = msg.err != nil
		if msg.err != nil {
			m.status = msg.message + "：" + msg.err.Error()
		} else {
			m.status = msg.message
		}
	case previewStarted, previewEvent, previewExited:
		return m.updatePreview(msg)
	case tea.KeyMsg:
		m.statusNotice = false
		m.lastClick = mouseClick{}
		next, cmd := m.handleInput(msg)
		updated := next.(model)
		var previewCmd tea.Cmd
		if !updated.searching || !updated.opts.paged {
			previewCmd = updated.syncPreview()
		}
		viewCmd := updated.startPagedView()
		return updated, tea.Batch(cmd, previewCmd, viewCmd, updated.startSelection())
	case tea.MouseMsg:
		m.statusNotice = false
		if msg.Action == tea.MouseActionPress {
			m.navigationCount = 0
		}
		next, cmd := m.handleMouse(msg, time.Now())
		updated := next.(model)
		var previewCmd tea.Cmd
		if !updated.searching || !updated.opts.paged {
			previewCmd = updated.syncPreview()
		}
		viewCmd := updated.startPagedView()
		return updated, tea.Batch(cmd, previewCmd, viewCmd, updated.startSelection())
	}
	preview := m.syncPreview()
	refresh := m.startLiveRefresh()
	view := m.startPagedView()
	return m, tea.Batch(preview, refresh, view, m.startSelection())
}
