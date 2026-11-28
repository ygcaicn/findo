package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *model) requestPreview(path string, delay time.Duration) tea.Cmd {
	if path != m.previewPath || !m.previewOpen {
		m.previewMode = "quicklook"
	}
	m.previewID = m.preview.request()
	m.previewPath, m.previewOpen = path, path != ""
	m.previewEntry = path
	id, controller, mode := m.previewID, m.preview, m.previewMode
	if !m.statusNotice {
		if path == "" {
			m.status, m.statusErr = tr("预览已关闭"), false
		} else {
			m.status, m.statusErr = tr("预览：")+filepath.Base(path), false
		}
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
	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "j", "k", "J", "K", "h", "l", "d", "u", "a", "o", "x", "c", "y", "s", "r", "g", "G":
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}, true
	case "shift+j":
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'J'}}, true
	case "shift+k":
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'K'}}, true
	case "space":
		return tea.KeyMsg{Type: tea.KeySpace}, true
	case "left", "up":
		return tea.KeyMsg{Type: tea.KeyUp}, true
	case "right", "down":
		return tea.KeyMsg{Type: tea.KeyDown}, true
	case "shift+up", "shift+left":
		return tea.KeyMsg{Type: tea.KeyShiftUp}, true
	case "shift+down", "shift+right":
		return tea.KeyMsg{Type: tea.KeyShiftDown}, true
	case "shift+home":
		return tea.KeyMsg{Type: tea.KeyShiftHome}, true
	case "shift+end":
		return tea.KeyMsg{Type: tea.KeyShiftEnd}, true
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
	if m.previewOpen {
		cmd := m.requestPreview("", 0)
		return m, cmd
	}
	cmd := m.requestFocusedPreview(0)
	return m, cmd
}

func (m *model) requestFocusedPreview(delay time.Duration) tea.Cmd {
	file, ok := m.focusedFile()
	if !ok {
		if m.previewOpen {
			return m.requestPreview("", 0)
		}
		return nil
	}
	path := file.path
	if file.groupKey != "" {
		path = file.groupPreviewPath
		if path == "" {
			var err error
			path, err = m.preview.groupSnapshot(m.tree.index, file)
			if err != nil {
				m.status, m.statusErr = tr("无法打开预览：")+err.Error(), true
				return nil
			}
		}
	}
	cmd := m.requestPreview(path, delay)
	m.previewEntry = file.path
	if !m.statusNotice {
		m.status, m.statusErr = tr("预览：")+file.name, false
	}
	return cmd
}

func (m *model) syncPreview() tea.Cmd {
	if !m.previewOpen || m.focusedPath() == m.previewEntry {
		return nil
	}
	// Coalesce held arrow keys so only the last item launches Quick Look.
	return m.requestFocusedPreview(100 * time.Millisecond)
}

func (m model) updatePreview(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case previewStarted:
		if msg.id != m.previewID {
			return m, nil
		}
		if msg.err != nil {
			m.previewOpen, m.previewPath = false, ""
			m.status, m.statusErr = tr("无法打开预览：")+msg.err.Error(), true
		} else if msg.process != nil && m.previewProcess != msg.process {
			m.previewProcess = msg.process
			return m, waitPreviewMessage(msg.process)
		}
	case previewEvent:
		if msg.process != m.previewProcess {
			return m, nil
		}
		if msg.Type == "key" || msg.Type == "navigate" || msg.Type == "select" {
			m.statusNotice = false
		}
		var cmd tea.Cmd
		if m.previewOpen {
			switch msg.Type {
			case "key":
				if key, ok := previewListKey(msg.Key); ok {
					if m.treeEnabled() {
						if msg.Key == "left" {
							key = tea.KeyMsg{Type: tea.KeyLeft}
						}
						if msg.Key == "right" {
							key = tea.KeyMsg{Type: tea.KeyRight}
						}
					}
					if m.searching && m.searchError != nil {
						break
					}
					requiresCurrentItem := msg.Key == "d" || msg.Key == "backspace" || msg.Key == "c" || msg.Key == "x"
					if requiresCurrentItem && (msg.ID != m.previewID || msg.Path != m.previewPath || m.previewEntry != m.focusedPath()) {
						m.status = tr("预览正在切换，待当前文件显示后可操作")
						break
					}
					m.lastClick = mouseClick{}
					m.searching = false
					next, keyCmd := m.handleKey(key)
					m = next.(model)
					var previewCmd tea.Cmd
					if m.previewOpen && m.focusedPath() != m.previewEntry {
						previewCmd = m.requestFocusedPreview(0)
					}
					cmd = tea.Batch(keyCmd, previewCmd)
				}
			case "navigate":
				m.navigationCount = 0
				if m.fileOperationBusy() {
					break
				}
				m.moveCursor(max(-1, min(msg.Delta, 1)))
				cmd = m.syncPreview()
			case "select":
				m.navigationCount = 0
				if m.fileOperationBusy() {
					break
				}
				if file, ok := m.focusedFile(); ok && file.groupKey != "" {
					if msg.ID == m.previewID && msg.Path == m.previewPath && m.previewEntry == file.path {
						m.toggleFocusedSelection()
					}
					break
				}
				if m.rows != nil {
					if id, err := m.rows.idForPath(context.Background(), msg.Path); err == nil {
						if file, err := m.rows.get(context.Background(), id); err == nil {
							m.toggleSQLiteSelection(id, file.size)
						}
					}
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
					if !m.statusNotice {
						m.status, m.statusErr = tr("原生预览：")+m.previewTitle(msg.Path), false
						if msg.Mode == "player" {
							m.status = tr("原生播放器：") + m.previewTitle(msg.Path)
						}
					}
				}
			case "closed":
				if msg.ID == m.previewID {
					m.navigationCount = 0
					m.previewOpen, m.previewPath = false, ""
					m.status, m.statusErr = tr("预览已关闭"), false
				}
			case "error":
				if msg.ID == m.previewID {
					m.status, m.statusErr = tr("原生预览：")+tr(msg.Message), true
				}
			}
		}
		command := tea.Batch(cmd, m.startPagedView(), m.startSelection(), waitPreviewMessage(msg.process))
		return m, command
	case previewExited:
		if msg.id != m.previewID || (msg.process != nil && msg.process != m.previewProcess) || !m.previewOpen {
			return m, nil
		}
		m.previewProcess = nil
		m.navigationCount = 0
		if msg.err != nil && m.previewMode != "player" && isVideoPath(m.previewPath) {
			m.previewMode = "player"
			cmd := m.requestPreview(m.previewPath, 0)
			m.status, m.statusErr = tr("Quick Look 异常，正在切换原生播放器…"), true
			return m, cmd
		}
		m.previewOpen, m.previewPath = false, ""
		m.status, m.statusErr = tr("预览已关闭"), msg.err != nil
		if msg.err != nil {
			m.status = tr("预览结束：") + msg.err.Error()
		}
	}
	cmd := m.syncPreview()
	return m, cmd
}

func (m model) previewTitle(path string) string {
	if file, ok := m.focusedFile(); ok && file.groupKey != "" && file.path == m.previewEntry {
		return file.name
	}
	return filepath.Base(path)
}
