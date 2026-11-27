package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type tickMsg time.Time

type actionResult struct {
	message string
	err     error
}

type model struct {
	opts           options
	files          []fileEntry
	visible        []int
	selected       map[string]bool
	cursor         int
	offset         int
	width          int
	height         int
	sort           sortMode
	query          string
	querySaved     string
	searching      bool
	help           bool
	scanning       bool
	trashing       bool
	restoring      bool
	frame          int
	status         string
	statusErr      bool
	scanCtx        context.Context
	cancelScan     context.CancelFunc
	preview        *previewController
	previewID      uint64
	previewPath    string
	previewOpen    bool
	previewMode    string
	previewProcess *previewProcess
	lastClick      mouseClick
	trashedCount   int
	trashedBytes   int64
	undoSteps      [][]trashedFile
}

func newModel(opts options) model {
	ctx, cancel := context.WithCancel(context.Background())
	return model{
		opts: opts, selected: make(map[string]bool), width: 100, height: 28,
		scanning: true, scanCtx: ctx, cancelScan: cancel,
		status:  "正在递归扫描，Esc 可取消…",
		preview: newPreviewController(),
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.scanCommand(), tickCommand())
}

func (m model) scanCommand() tea.Cmd {
	return func() tea.Msg {
		if m.opts.find.active() {
			return scanWithFind(m.scanCtx, m.opts.findRoot, m.opts.find, m.opts.filter)
		}
		return scanDirectory(m.scanCtx, m.opts.root, m.opts.filter)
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
		if m.scanning || m.trashing || m.restoring {
			return m, tickCommand()
		}
	case scanResult:
		m.lastClick = mouseClick{}
		focus := m.focusedPath()
		m.scanning = false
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
			m.status = fmt.Sprintf("扫描已取消，展示已发现的 %d 个文件；r 重新扫描", len(m.files))
		case msg.err != nil:
			m.status = "扫描失败：" + msg.err.Error()
		case msg.skipped > 0:
			m.status = fmt.Sprintf("扫描完成 · 跳过 %d 个无法读取的文件或目录：%v", msg.skipped, msg.firstErr)
		default:
			m.status = fmt.Sprintf("扫描完成 · %d 个文件 · %s", len(m.files), formatBytes(msg.bytes))
		}
	case trashResult:
		m.lastClick = mouseClick{}
		m.applyTrashResult(msg)
	case restoreResult:
		m.lastClick = mouseClick{}
		m.applyRestoreResult(msg)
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
		m.lastClick = mouseClick{}
		next, cmd := m.handleInput(msg)
		updated := next.(model)
		previewCmd := updated.syncPreview()
		return updated, tea.Batch(cmd, previewCmd)
	case tea.MouseMsg:
		next, cmd := m.handleMouse(msg, time.Now())
		updated := next.(model)
		previewCmd := updated.syncPreview()
		return updated, tea.Batch(cmd, previewCmd)
	}
	cmd := m.syncPreview()
	return m, cmd
}
