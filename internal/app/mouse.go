package app

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type mouseClick struct {
	path string
	x, y int
	at   time.Time
}

func (m model) handleMouse(event tea.MouseMsg, now time.Time) (tea.Model, tea.Cmd) {
	if m.textSelecting || m.help || m.fileOperationBusy() || m.width < minimumWidth || m.height < minimumHeight {
		return m, nil
	}
	if event.Action != tea.MouseActionPress {
		return m, nil
	}
	if event.X < 0 || event.X >= m.width || event.Y < 0 || event.Y >= m.height {
		m.lastClick = mouseClick{}
		return m, nil
	}
	switch event.Button {
	case tea.MouseButtonWheelUp:
		m.scrollList(-3)
		return m, nil
	case tea.MouseButtonWheelDown:
		m.scrollList(3)
		return m, nil
	case tea.MouseButtonLeft:
		if m.searching && m.searchError != nil {
			return m, nil
		}
	case tea.MouseButtonRight:
		if !m.treeEnabled() {
			return m, nil
		}
	default:
		return m, nil
	}
	if event.Y == fileListTop-1 {
		if event.Button != tea.MouseButtonLeft {
			return m, nil
		}
		m.lastClick = mouseClick{}
		if column, ok := m.tableLayout().columnAt(event.X, m.width); ok {
			m.searching = false
			m.sortByColumn(column)
		}
		return m, nil
	}
	row := event.Y - fileListTop
	index := m.offset + row
	if event.X < 1 || event.X >= m.width-1 || row < 0 || row >= m.pageSize() || index >= m.visibleCount() {
		m.lastClick = mouseClick{}
		return m, nil
	}
	m.searching = false
	m.userNavigated = true
	m.cursor = index
	m.keepVisible()
	if event.Button == tea.MouseButtonRight {
		m.enterTree()
		return m, nil
	}
	// Include one cell on either side of the selection circle as a click target.
	if event.X >= 2 && event.X <= 4 {
		m.lastClick = mouseClick{}
		m.toggleFocusedSelection()
		return m, nil
	}
	path := m.focusedPath()
	last := m.lastClick
	elapsed := now.Sub(last.at)
	if last.path == path && last.y == event.Y && event.X >= last.x-1 && event.X <= last.x+1 && elapsed >= 0 && elapsed <= 350*time.Millisecond {
		m.lastClick = mouseClick{}
		if m.treeEnabled() && m.enterTree() {
			return m, nil
		}
		return m.togglePreview()
	}
	m.lastClick = mouseClick{path: path, x: event.X, y: event.Y, at: now}
	return m, nil
}

func (m *model) toggleFocusedSelection() {
	if m.treeEnabled() {
		m.treeSelection(m.cursor, m.cursor, true)
		return
	}
	if m.rows != nil {
		if id, ok := m.rowOrder.at(m.cursor); ok {
			if file, exists := m.focusedFile(); exists {
				m.toggleSQLiteSelection(id, file.size)
			}
		}
		return
	}
	if file, ok := m.focusedFile(); ok {
		if m.selected[file.path] {
			delete(m.selected, file.path)
		} else {
			m.selected[file.path] = true
		}
	}
}

func (m *model) scrollList(delta int) {
	m.userNavigated = true
	m.lastClick = mouseClick{}
	m.offset = max(0, min(m.offset+delta, max(0, m.visibleCount()-m.pageSize())))
	m.cursor = max(m.offset, min(m.cursor, min(m.visibleCount()-1, m.offset+m.pageSize()-1)))
}
