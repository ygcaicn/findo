package main

import (
	"fmt"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func mouse(m model, x, y int, button tea.MouseButton, action tea.MouseAction) model {
	next, _ := m.Update(tea.MouseMsg{X: x, Y: y, Button: button, Action: action})
	return next.(model)
}

func TestMouseFocusSelectionAndRelease(t *testing.T) {
	m := fixtureModel(t)
	m = mouse(m, 35, fileListTop+1, tea.MouseButtonLeft, tea.MouseActionPress)
	if m.cursor != 1 || len(m.selected) != 0 || m.previewOpen {
		t.Fatal("single click should focus only")
	}
	m = mouse(m, 3, fileListTop+2, tea.MouseButtonLeft, tea.MouseActionPress)
	if m.cursor != 2 || !m.selected[m.files[2].path] {
		t.Fatal("circle should toggle selection on the clicked row")
	}
	m = mouse(m, 3, fileListTop+2, tea.MouseButtonLeft, tea.MouseActionRelease)
	if len(m.selected) != 1 {
		t.Fatal("release must not toggle selection again")
	}
	m = mouse(m, 3, fileListTop+2, tea.MouseButtonLeft, tea.MouseActionPress)
	if len(m.selected) != 0 || m.previewOpen {
		t.Fatal("repeated circle clicks must only toggle selection")
	}
}

func TestMouseDoubleClickPreviewAndKeyboardReset(t *testing.T) {
	m := fixtureModel(t)
	m = mouse(m, 35, fileListTop, tea.MouseButtonLeft, tea.MouseActionPress)
	m = mouse(m, 35, fileListTop, tea.MouseButtonLeft, tea.MouseActionRelease)
	m = mouse(m, 35, fileListTop, tea.MouseButtonLeft, tea.MouseActionPress)
	if !m.previewOpen || m.previewPath != m.files[0].path {
		t.Fatal("double click should open preview")
	}
	m = mouse(m, 35, fileListTop+1, tea.MouseButtonLeft, tea.MouseActionPress)
	if m.previewPath != m.files[1].path {
		t.Fatal("clicking another row should update an open preview")
	}
	m = mouse(m, 35, fileListTop+1, tea.MouseButtonLeft, tea.MouseActionPress)
	if m.previewOpen {
		t.Fatal("double click on the current file should close preview")
	}
	m = mouse(m, 35, fileListTop, tea.MouseButtonLeft, tea.MouseActionPress)
	m = press(m, tea.KeyMsg{Type: tea.KeyDown})
	m = mouse(m, 35, fileListTop, tea.MouseButtonLeft, tea.MouseActionPress)
	if m.previewOpen {
		t.Fatal("intervening keyboard input must reset double-click detection")
	}
	m.lastClick.at = time.Now().Add(-time.Second)
	m = mouse(m, 35, fileListTop, tea.MouseButtonLeft, tea.MouseActionPress)
	if m.previewOpen {
		t.Fatal("slow clicks must not count as double clicks")
	}
}

func TestMouseFilteredRowsAndIgnoredAreas(t *testing.T) {
	m := fixtureModel(t)
	m.query, m.searching = ".txt", true
	m.rebuildVisible("")
	m = mouse(m, 3, fileListTop, tea.MouseButtonLeft, tea.MouseActionPress)
	if m.searching || m.query != ".txt" || !m.selected[m.files[1].path] {
		t.Fatal("mouse must map the visible row to the filtered file and apply search")
	}
	for _, location := range [][2]int{{3, 4}, {35, fileListTop + 1}, {35, m.height - 1}, {0, fileListTop}, {-1, fileListTop}, {m.width, fileListTop}} {
		m = mouse(m, location[0], location[1], tea.MouseButtonLeft, tea.MouseActionPress)
		if len(m.selected) != 1 || m.cursor != 0 || m.previewOpen {
			t.Fatalf("click outside file rows changed state: %v", location)
		}
	}
	for _, state := range []string{"help", "trashing", "small"} {
		test := fixtureModel(t)
		switch state {
		case "help":
			test.help = true
		case "trashing":
			test.trashing = true
		case "small":
			test.width = 20
		}
		test = mouse(test, 3, fileListTop, tea.MouseButtonLeft, tea.MouseActionPress)
		if len(test.selected) != 0 {
			t.Errorf("mouse should be ignored in %s state", state)
		}
	}
}

func TestMouseWheelAndOffsetClick(t *testing.T) {
	m := fixtureModel(t)
	m.height = 16
	for i := 0; i < 30; i++ {
		m.files = append(m.files, fileEntry{path: fmt.Sprintf("/fixture/%d", i), name: fmt.Sprintf("file-%d.txt", i)})
	}
	m.rebuildVisible("")
	m = mouse(m, 35, 8, tea.MouseButtonWheelDown, tea.MouseActionPress)
	if m.offset != 3 || m.cursor != 3 {
		t.Fatalf("wheel should scroll the viewport: offset=%d cursor=%d", m.offset, m.cursor)
	}
	path := m.files[m.visible[5]].path
	m = mouse(m, 3, fileListTop+2, tea.MouseButtonLeft, tea.MouseActionPress)
	if m.cursor != 5 || !m.selected[path] {
		t.Fatal("click after scrolling must use the viewport offset")
	}
	for i := 0; i < 30; i++ {
		m = mouse(m, 35, 8, tea.MouseButtonWheelDown, tea.MouseActionPress)
	}
	if m.offset != len(m.visible)-m.pageSize() || m.cursor < m.offset || m.cursor >= len(m.visible) {
		t.Fatal("wheel should stop at the end and keep focus visible")
	}
	for i := 0; i < 30; i++ {
		m = mouse(m, 35, 8, tea.MouseButtonWheelUp, tea.MouseActionPress)
	}
	if m.offset != 0 || m.cursor >= m.pageSize() {
		t.Fatal("wheel should stop at the beginning")
	}
}
