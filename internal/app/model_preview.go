package app

import (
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
	case "j", "k", "l", "d", "u", "a", "o", "c", "s", "r", "g", "G":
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

func (m model) updatePreview(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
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
				if m.trashing || m.restoring {
					break
				}
				m.moveCursor(max(-1, min(msg.Delta, 1)))
				cmd = m.syncPreview()
			case "select":
				if m.trashing || m.restoring {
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
	}
	cmd := m.syncPreview()
	return m, cmd
}
