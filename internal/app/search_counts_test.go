//go:build cgo

package app

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func assertViewCounts(t *testing.T, m model, visible, total int) {
	t.Helper()
	view := m.View()
	if !strings.Contains(view, fmt.Sprintf("%d/%d ", visible, total)) {
		t.Fatalf("summary does not show %d/%d: %s", visible, total, view)
	}
	if visible > 0 && !strings.Contains(view, fmt.Sprintf("[%d/%d]", m.cursor+1, visible)) {
		t.Fatalf("focused row does not use the result count %d: %s", visible, view)
	}
	if visible == 0 && strings.Contains(view, "[1/") {
		t.Fatalf("empty results retained a focused-row count: %s", view)
	}
}

func TestCachedSearchCountsFollowVisibleResults(t *testing.T) {
	m := fixtureModel(t)
	m.query = ".mp4"
	m.filterVisible("")
	m.appliedQuery = m.query
	m.opts.paged = true
	m.scanning, m.startupCached = true, true
	m.sqliteStats = &sqliteViewStats{total: 1381425, visible: 28}
	assertViewCounts(t, m, 28, 1381425)

	m = press(m, runes("/"))
	m = press(m, runes(" !large"))
	if m.visibleCount() != 1 {
		t.Fatalf("search did not filter cached rows: %d", m.visibleCount())
	}
	assertViewCounts(t, m, 1, 1381425)

	m = press(m, runes(" !tiny"))
	assertViewCounts(t, m, 0, 1381425)
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	assertViewCounts(t, m, 3, 1381425)
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	assertViewCounts(t, m, 28, 1381425)
}

func TestStreamingSearchCountsFollowUpdateMessages(t *testing.T) {
	m := sqliteFixtureModel(t, 256)
	// A startup summary must not override counts from the live SQLite list.
	m.startupCached = true
	m.sqliteStats = &sqliteViewStats{total: 1381425, visible: 28}
	m.query = "file-00"
	m.filterVisible("")
	command := m.startPagedView()
	t.Cleanup(m.viewCancel)
	batch := command().(tea.BatchMsg)
	done := make(chan struct{})
	go func() { batch[0](); close(done) }()
	matched, batches := 0, 0
	for message := range m.viewStream {
		if message.partial {
			matched += len(message.ids)
			batches++
		}
		next, _ := m.Update(message)
		m = next.(model)
		assertViewCounts(t, m, matched, 256)
	}
	<-done
	if m.viewWorking || matched != 100 || batches < 2 {
		t.Fatalf("incomplete streamed results: working=%t matches=%d batches=%d", m.viewWorking, matched, batches)
	}
}
