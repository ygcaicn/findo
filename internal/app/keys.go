package app

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
)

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
		if m.trashing || m.restoring {
			m.status = "文件操作正在执行，请稍候再退出…"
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
	if m.trashing || m.restoring {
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
	case "u":
		if m.scanning {
			m.status = "扫描结束后可撤回删除"
			return m, nil
		}
		if len(m.undoSteps) == 0 {
			m.status, m.statusErr = "没有可撤回的删除；本次运行最多保留 100 步", false
			return m, nil
		}
		return m.undoDelete()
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
