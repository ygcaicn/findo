package app

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func (m model) handleInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// A terminal can coalesce fast typing into one rune event. Dispatch
	// those keys in order, while pasted text must never trigger shortcuts.
	if msg.Paste && !m.searching {
		m.navigationCount = 0
		return m, nil
	}
	if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Alt && !m.searching {
		for index, r := range msg.Runes {
			if m.searching {
				return m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: msg.Runes[index:]})
			}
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
	if m.searching || m.help || m.fileOperationBusy() {
		m.navigationCount = 0
	} else {
		if key.Type == tea.KeyRunes && !key.Alt && len(name) == 1 && name[0] >= '0' && name[0] <= '9' {
			digit := int(name[0] - '0')
			limit := int(^uint(0) >> 1)
			if m.navigationCount > (limit-digit)/10 {
				m.navigationCount = limit
			} else {
				m.navigationCount = m.navigationCount*10 + digit
			}
			return m, nil
		}
		if m.navigationCount > 0 && (name == " " || name == "space") {
			return m, nil
		}
		if m.navigationCount > 0 && name == "esc" {
			m.navigationCount = 0
			return m, nil
		}
	}
	count := min(max(1, m.navigationCount), max(1, m.visibleCount()))
	m.navigationCount = 0
	if m.searching && key.Type == tea.KeyRunes && !key.Alt {
		return m.handleSearch(key)
	}
	if name == "q" && !m.searching && m.previewOpen {
		return m.togglePreview()
	}
	if name == "ctrl+c" || (!m.searching && name == "q") {
		if m.fileOperationBusy() {
			m.status = tr("文件操作正在执行，请稍候再退出…")
			return m, nil
		}
		m.cancelScan()
		if m.viewCancel != nil {
			m.viewCancel()
		}
		m.watcher.Close()
		m.preview.Close()
		return m, tea.Quit
	}
	if name == "m" && !m.searching {
		m.textSelecting = !m.textSelecting
		if m.textSelecting {
			return m, tea.DisableMouse
		}
		return m, tea.EnableMouseCellMotion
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
	if name == "R" {
		command := m.toggleAutoRefresh()
		return m, command
	}
	if m.fileOperationBusy() {
		if m.activeOperation == nil {
			return m, nil
		}
		switch name {
		case "up", "down", "j", "k", "home", "end", "g", "G", "pgup", "pgdown":
		default:
			return m, nil
		}
	}
	switch name {
	case "up", "down", "j", "k", "home", "end", "g", "G", "pgup", "pgdown", "shift+up", "shift+down", "J", "K":
		m.userNavigated = true
	}
	switch name {
	case "shift+up", "shift+left", "K":
		m.selectAndMoveCursor(-count)
	case "shift+down", "shift+right", "J":
		m.selectAndMoveCursor(count)
	case "shift+home":
		m.selectAndMoveCursor(-m.cursor)
	case "shift+end":
		m.selectAndMoveCursor(m.visibleCount() - 1 - m.cursor)
	case "up", "k":
		m.moveCursor(-count)
	case "down", "j":
		m.moveCursor(count)
	case "pgup", "ctrl+b":
		m.moveCursor(-m.pageSize())
	case "pgdown", "ctrl+f":
		m.moveCursor(m.pageSize())
	case "home", "g":
		m.cursor = 0
		m.keepVisible()
	case "end", "G":
		m.cursor = max(0, m.visibleCount()-1)
		m.keepVisible()
	case " ", "space", "tab":
		m.toggleFocusedSelection()
	case "right", "l":
		if m.treeEnabled() {
			m.enterTree()
		}
	case "left", "h":
		if m.treeEnabled() {
			m.leaveTree()
		}
	case "a":
		m.toggleAllVisible()
	case "esc":
		switch {
		case m.previewOpen:
			return m.togglePreview()
		case m.scanning:
			m.watchPaused = true
			m.cancelScan()
		case m.viewWorking:
			m.viewCancel()
			m.viewGeneration++
			m.viewWorking = false
			if m.viewPrevious != nil {
				m.rowOrder = m.viewPrevious
				m.appliedQuery, m.appliedSort = m.viewPreviousQuery, m.viewPreviousSort
				m.viewPrevious = nil
				m.cursor = max(0, min(m.cursor, m.visibleCount()-1))
				m.keepVisible()
			}
			m.status, m.statusErr = tr("已取消列表任务，保留原列表"), false
		case m.query != "":
			focus := m.focusedPath()
			m.query = ""
			m.rebuildVisible(focus)
		case m.selectionCount() > 0:
			m.rowSelection = nil
			m.selectionGeneration++
			m.selectionWorking = false
			clear(m.selected)
			m.status, m.statusErr = tr("已清空选择"), false
		}
	case "/":
		m.searching = true
		m.querySaved = m.query
		m.historyPosition = len(m.queryHistory)
		m.historyDraft = m.query
		m.searchCursor = len(m.query)
	case "s":
		m.setSort((m.sort + 1) % sortModeCount)
	case "r":
		if !m.scanning {
			m.watchPaused = false
			m.watchRetry = false
			m.watchPending = fileChanges{}
			m.cancelScan()
			m.scanCtx, m.cancelScan = context.WithCancel(context.Background())
			m.scanning = true
			m.manualRefreshing = true
			m.liveGeneration++
			m.status, m.statusErr = tr("正在重新扫描，Esc 可取消…"), false
			return m, tea.Batch(m.scanCommand(), tickCommand())
		}
	case "u":
		if m.scanning && !m.canInterruptScan() {
			m.status = tr("扫描结束后可撤回移动")
			return m, nil
		}
		if len(m.undoSteps) == 0 {
			m.status, m.statusErr = tr("没有可撤回的移动；最多保留最近 100 步"), false
			return m, nil
		}
		return m.undoLastMove()
	case "d", "backspace", "ctrl+h":
		if m.scanning && !m.canInterruptScan() {
			m.status = tr("扫描结束后可移入废纸篓；Esc 可取消扫描")
			return m, nil
		}
		if m.selectionWorking {
			m.status = tr("正在准备选择，请稍候…")
			return m, nil
		}
		if m.rows != nil {
			command := m.beginRowOperation(trashMove, nil)
			return m, command
		}
		targets := m.trashTargets()
		if len(targets) > 0 {
			m.trashing = true
			m.status, m.statusErr = fmt.Sprintf(tr("正在将 %s 移入废纸篓…"), entryCountLabel(len(targets), containsDirectories(targets))), false
			hooks := m.opts.hooks
			command := m.scheduleFileOperation(func() tea.Msg { return moveToTrashWithHooks(targets, hooks) })
			return m, command
		}
	case "p":
		return m.togglePreview()
	case "enter":
		if m.treeEnabled() && m.enterTree() {
			return m, nil
		}
		return m.togglePreview()
	case "o":
		if file, ok := m.focusedFile(); ok {
			if file.groupKey != "" {
				m.enterTree()
				return m, nil
			}
			return m, func() tea.Msg {
				return actionResult{message: tr("已在 Finder 中显示 ") + safeText(file.name), err: revealFile(file.path)}
			}
		}
	case "x":
		if file, ok := m.focusedFile(); ok {
			if file.groupKey != "" {
				m.enterTree()
				return m, nil
			}
			return m, func() tea.Msg {
				return actionResult{message: tr("已打开 ") + safeText(file.displayName()), err: openFile(file.path)}
			}
		}
	case "c":
		return m.collectSelection()
	case "y":
		if file, ok := m.focusedFile(); ok {
			if file.groupKey != "" {
				if file.groupLocation != "" {
					path := file.groupLocation
					return m, func() tea.Msg {
						return actionResult{message: tr("已复制完整路径：") + safeText(path), err: copyPath(path)}
					}
				}
				return m, func() tea.Msg { return actionResult{message: tr("已复制名称"), err: copyPath(file.name)} }
			}
			return m, func() tea.Msg {
				return actionResult{message: tr("已复制完整路径：") + safeText(file.path), err: copyPath(file.path)}
			}
		}
	case "?":
		m.help = true
	}
	return m, nil
}

func (m model) handleSearch(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.searchCursor = max(0, min(m.searchCursor, len(m.query)))
	previous := m.query
	name := key.String()
	if key.Type == tea.KeyRunes && !key.Alt {
		name = ""
	}
	switch name {
	case "up", "ctrl+p":
		if m.historyPosition == len(m.queryHistory) {
			m.historyDraft = m.query
		}
		if m.historyPosition > 0 {
			m.historyPosition--
			m.query = m.queryHistory[m.historyPosition]
			m.searchCursor = len(m.query)
		}
	case "down", "ctrl+n":
		if m.historyPosition < len(m.queryHistory) {
			m.historyPosition++
			if m.historyPosition == len(m.queryHistory) {
				m.query = m.historyDraft
			} else {
				m.query = m.queryHistory[m.historyPosition]
			}
			m.searchCursor = len(m.query)
		}
	case "enter":
		if m.searchError == nil {
			m.searching = false
			m.rememberQuery()
			m.searchDue = time.Time{}
		}
		return m, nil
	case "esc":
		m.query = m.querySaved
		m.searching = false
		m.searchCursor = len(m.query)
	case "left", "ctrl+b":
		m.searchCursor = previousSearchCharacter(m.query, m.searchCursor)
		return m, nil
	case "right", "ctrl+f":
		m.searchCursor = nextSearchCharacter(m.query, m.searchCursor)
		return m, nil
	case "home", "ctrl+a":
		m.searchCursor = 0
		return m, nil
	case "end", "ctrl+e":
		m.searchCursor = len(m.query)
		return m, nil
	case "alt+left", "ctrl+left", "alt+b":
		m.searchCursor = previousSearchWord(m.query, m.searchCursor)
		return m, nil
	case "alt+right", "ctrl+right", "alt+f":
		m.searchCursor = nextSearchWord(m.query, m.searchCursor)
		return m, nil
	case "backspace", "ctrl+h":
		start := previousSearchCharacter(m.query, m.searchCursor)
		m.query = m.query[:start] + m.query[m.searchCursor:]
		m.searchCursor = start
	case "delete", "ctrl+d":
		end := nextSearchCharacter(m.query, m.searchCursor)
		m.query = m.query[:m.searchCursor] + m.query[end:]
	case "ctrl+w", "alt+backspace":
		start := previousSearchWord(m.query, m.searchCursor)
		m.query = m.query[:start] + m.query[m.searchCursor:]
		m.searchCursor = start
	case "alt+d", "ctrl+delete":
		end := nextSearchWord(m.query, m.searchCursor)
		m.query = m.query[:m.searchCursor] + m.query[end:]
	case "ctrl+k":
		m.query = m.query[:m.searchCursor]
	case "ctrl+u":
		m.query = ""
		m.searchCursor = 0
	default:
		text := ""
		if key.Type == tea.KeySpace {
			text = " "
		} else if key.Type == tea.KeyRunes {
			text = safeSearchInput(string(key.Runes))
		}
		if text == "" {
			return m, nil
		}
		m.query = m.query[:m.searchCursor] + text + m.query[m.searchCursor:]
		m.searchCursor += len(text)
	}
	if m.query != previous {
		m.cursor, m.offset = 0, 0
		m.filterVisible("")
		m.updateScanFilter()
		if m.opts.paged {
			m.searchRevision++
			revision := m.searchRevision
			m.searchDue = time.Now().Add(120 * time.Millisecond)
			if m.viewCancel != nil {
				m.viewCancel()
				m.viewGeneration++
				m.viewWorking = false
			}
			return m, tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg { return searchDebounceMsg{revision} })
		}
	}
	return m, nil
}
