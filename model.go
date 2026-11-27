package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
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
		if m.scanning || m.trashing {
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
	case actionResult:
		m.statusErr = msg.err != nil
		if msg.err != nil {
			m.status = msg.message + "：" + msg.err.Error()
		} else {
			m.status = msg.message
		}
	case previewStarted:
		if msg.id != m.previewID {
			return m, nil
		}
		if msg.err != nil {
			m.previewOpen, m.previewPath = false, ""
			m.status, m.statusErr = "无法打开预览："+msg.err.Error(), true
		} else if msg.process != nil && m.previewProcess != msg.process {
			m.previewProcess = msg.process
			return m, waitPreviewMessage(msg.process)
		}
	case previewEvent:
		if msg.process != m.previewProcess {
			return m, nil
		}
		var cmd tea.Cmd
		if m.previewOpen {
			switch msg.Type {
			case "key":
				if key, ok := previewListKey(msg.Key); ok {
					deleting := msg.Key == "d" || msg.Key == "backspace"
					if deleting && (msg.ID != m.previewID || msg.Path != m.previewPath || msg.Path != m.focusedPath()) {
						m.status = "预览正在切换，待当前文件显示后可删除"
						break
					}
					m.lastClick = mouseClick{}
					m.searching = false
					next, keyCmd := m.handleKey(key)
					m = next.(model)
					var previewCmd tea.Cmd
					if m.previewOpen && m.focusedPath() != m.previewPath {
						previewCmd = m.requestPreview(m.focusedPath(), 0)
					}
					cmd = tea.Batch(keyCmd, previewCmd)
				}
			case "navigate":
				if m.trashing {
					break
				}
				m.moveCursor(max(-1, min(msg.Delta, 1)))
				cmd = m.syncPreview()
			case "select":
				if m.trashing {
					break
				}
				for _, file := range m.files {
					if file.path == msg.Path {
						if m.selected[file.path] {
							delete(m.selected, file.path)
						} else {
							m.selected[file.path] = true
						}
						break
					}
				}
			case "ready":
				if msg.ID == m.previewID {
					m.previewMode = msg.Mode
					m.status, m.statusErr = "原生预览："+filepath.Base(msg.Path)+" · j/k 移动 · l 选中 · d 废纸篓", false
					if msg.Mode == "player" {
						m.status = "原生播放器：" + filepath.Base(msg.Path) + " · j/k 移动 · l 选中 · d 废纸篓"
					}
				}
			case "closed":
				if msg.ID == m.previewID {
					m.previewOpen, m.previewPath = false, ""
					m.status, m.statusErr = "预览已关闭", false
				}
			case "error":
				if msg.ID == m.previewID {
					m.status, m.statusErr = "原生预览："+msg.Message, true
				}
			}
		}
		return m, tea.Batch(cmd, waitPreviewMessage(msg.process))
	case previewExited:
		if msg.id != m.previewID || (msg.process != nil && msg.process != m.previewProcess) || !m.previewOpen {
			return m, nil
		}
		m.previewProcess = nil
		if msg.err != nil && m.previewMode != "player" && isVideoPath(m.previewPath) {
			m.previewMode = "player"
			cmd := m.requestPreview(m.previewPath, 0)
			m.status, m.statusErr = "Quick Look 异常，正在切换原生播放器…", true
			return m, cmd
		}
		m.previewOpen, m.previewPath = false, ""
		m.status, m.statusErr = "预览已关闭", msg.err != nil
		if msg.err != nil {
			m.status = "预览结束：" + msg.err.Error()
		}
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

func (m model) handleInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// A terminal can coalesce fast typing into one rune event. Dispatch
	// those keys in order, while pasted text must never trigger shortcuts.
	if msg.Paste && !m.searching {
		return m, nil
	}
	if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Alt && !m.searching {
		for _, r := range msg.Runes {
			next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			m = next.(model)
			if cmd != nil {
				return m, cmd
			}
		}
		return m, nil
	}
	return m.handleKey(msg)
}

func (m model) handleKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	name := key.String()
	if name == "ctrl+c" || (!m.searching && name == "q") {
		if m.trashing {
			m.status = "正在移入废纸篓，请稍候再退出…"
			return m, nil
		}
		m.cancelScan()
		m.preview.Close()
		return m, tea.Quit
	}
	if m.help {
		if name == "?" || name == "esc" || name == "enter" {
			m.help = false
		}
		return m, nil
	}
	if m.searching {
		return m.handleSearch(key)
	}
	if m.trashing {
		return m, nil
	}
	switch name {
	case "up", "k":
		m.moveCursor(-1)
	case "down", "j":
		m.moveCursor(1)
	case "pgup", "ctrl+b":
		m.moveCursor(-m.pageSize())
	case "pgdown", "ctrl+f":
		m.moveCursor(m.pageSize())
	case "home", "g":
		m.cursor = 0
		m.keepVisible()
	case "end", "G":
		m.cursor = max(0, len(m.visible)-1)
		m.keepVisible()
	case " ", "space", "l", "tab":
		m.toggleFocusedSelection()
	case "a":
		m.toggleAllVisible()
	case "esc":
		switch {
		case m.previewOpen:
			return m.togglePreview()
		case m.scanning:
			m.cancelScan()
		case m.query != "":
			focus := m.focusedPath()
			m.query = ""
			m.rebuildVisible(focus)
		case len(m.selected) > 0:
			clear(m.selected)
			m.status, m.statusErr = "已清空选择", false
		}
	case "/":
		m.searching = true
		m.querySaved = m.query
	case "s":
		m.setSort((m.sort + 1) % sortModeCount)
	case "r":
		if !m.scanning {
			m.cancelScan()
			m.scanCtx, m.cancelScan = context.WithCancel(context.Background())
			m.scanning = true
			m.status, m.statusErr = "正在重新扫描，Esc 可取消…", false
			return m, tea.Batch(m.scanCommand(), tickCommand())
		}
	case "d", "backspace", "ctrl+h":
		if m.scanning {
			m.status = "扫描结束后可移入废纸篓；Esc 可取消扫描"
			return m, nil
		}
		targets := m.trashTargets()
		if len(targets) > 0 {
			m.trashing = true
			m.status, m.statusErr = fmt.Sprintf("正在将 %d 个文件移入废纸篓…", len(targets)), false
			return m, tea.Batch(func() tea.Msg { return moveToTrash(targets) }, tickCommand())
		}
	case "p", "enter":
		return m.togglePreview()
	case "o":
		if file, ok := m.focusedFile(); ok {
			return m, func() tea.Msg {
				return actionResult{message: "已在 Finder 中显示 " + safeText(file.name), err: revealFile(file.path)}
			}
		}
	case "c":
		if file, ok := m.focusedFile(); ok {
			return m, func() tea.Msg {
				return actionResult{message: "已复制完整路径：" + safeText(file.path), err: copyPath(file.path)}
			}
		}
	case "?":
		m.help = true
	}
	return m, nil
}

func (m *model) requestPreview(path string, delay time.Duration) tea.Cmd {
	if path != m.previewPath || !m.previewOpen {
		m.previewMode = "quicklook"
	}
	m.previewID = m.preview.request()
	m.previewPath, m.previewOpen = path, path != ""
	id, controller, mode := m.previewID, m.preview, m.previewMode
	if path == "" {
		m.status, m.statusErr = "预览已关闭", false
	} else {
		m.status, m.statusErr = "预览："+filepath.Base(path)+" · p/Esc 关闭 · 空格/l 选中", false
	}
	return func() tea.Msg {
		if delay > 0 {
			time.Sleep(delay)
		}
		return controller.apply(id, path, mode)
	}
}

func waitPreviewMessage(process *previewProcess) tea.Cmd {
	return func() tea.Msg {
		select {
		case event := <-process.events:
			return event
		case event := <-process.done:
			return event
		}
	}
}

func previewListKey(name string) (tea.KeyMsg, bool) {
	switch name {
	case "j", "k", "l", "d", "a", "o", "c", "s", "r", "g", "G":
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}, true
	case "left", "up":
		return tea.KeyMsg{Type: tea.KeyUp}, true
	case "right", "down":
		return tea.KeyMsg{Type: tea.KeyDown}, true
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}, true
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}, true
	case "home":
		return tea.KeyMsg{Type: tea.KeyHome}, true
	case "end":
		return tea.KeyMsg{Type: tea.KeyEnd}, true
	case "pgup":
		return tea.KeyMsg{Type: tea.KeyPgUp}, true
	case "pgdown":
		return tea.KeyMsg{Type: tea.KeyPgDown}, true
	default:
		return tea.KeyMsg{}, false
	}
}

func isVideoPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mov", ".mp4", ".m4v", ".avi", ".mkv", ".webm":
		return true
	default:
		return false
	}
}

func (m model) togglePreview() (tea.Model, tea.Cmd) {
	path := ""
	if !m.previewOpen {
		path = m.focusedPath()
		if path == "" {
			return m, nil
		}
	}
	cmd := m.requestPreview(path, 0)
	return m, cmd
}

func (m *model) syncPreview() tea.Cmd {
	if !m.previewOpen || m.focusedPath() == m.previewPath {
		return nil
	}
	// Coalesce held arrow keys so only the last file launches Quick Look.
	return m.requestPreview(m.focusedPath(), 100*time.Millisecond)
}

func (m model) handleSearch(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "enter":
		m.searching = false
		return m, nil
	case "esc":
		m.query = m.querySaved
		m.searching = false
	case "backspace", "ctrl+h":
		runes := []rune(m.query)
		if len(runes) > 0 {
			m.query = string(runes[:len(runes)-1])
		}
	case "ctrl+u":
		m.query = ""
	default:
		if key.Type == tea.KeyRunes || key.Type == tea.KeySpace {
			m.query += safeText(string(key.Runes))
		}
	}
	m.cursor, m.offset = 0, 0
	m.rebuildVisible("")
	return m, nil
}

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
