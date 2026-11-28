package app

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestCountedNavigation(t *testing.T) {
	for _, test := range []struct {
		name     string
		keys     []tea.KeyMsg
		start    int
		want     int
		selected int
	}{
		{name: "coalesced", keys: []tea.KeyMsg{runes("100j")}, want: 100},
		{name: "spaced", keys: []tea.KeyMsg{runes("100 j")}, want: 100},
		{name: "separate events", keys: []tea.KeyMsg{runes("1"), runes("0"), runes("0"), {Type: tea.KeySpace}, runes("j")}, want: 100},
		{name: "up", start: 150, keys: []tea.KeyMsg{runes("100k")}, want: 50},
		{name: "arrows", keys: []tea.KeyMsg{runes("100"), {Type: tea.KeyDown}, runes("25"), {Type: tea.KeyUp}}, want: 75},
		{name: "consumed once", keys: []tea.KeyMsg{runes("100jj")}, want: 101},
		{name: "lower edge", keys: []tea.KeyMsg{runes("999j")}, want: 249},
		{name: "upper edge", start: 150, keys: []tea.KeyMsg{runes("999k")}},
		{name: "overflow down", start: 50, keys: []tea.KeyMsg{runes(strings.Repeat("9", 100) + "j")}, want: 249},
		{name: "overflow up", start: 50, keys: []tea.KeyMsg{runes(strings.Repeat("9", 100) + "k")}},
		{name: "extend selection", keys: []tea.KeyMsg{runes("100J")}, want: 100, selected: 101},
		{name: "extend upward", start: 150, keys: []tea.KeyMsg{runes("100K")}, want: 50, selected: 101},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := largeListModel(250)
			m.cursor = test.start
			m.keepVisible()
			for _, key := range test.keys {
				m = press(m, key)
			}
			if m.cursor != test.want || len(m.selected) != test.selected || m.navigationCount != 0 {
				t.Fatalf("cursor = %d, selected = %d, pending = %d", m.cursor, len(m.selected), m.navigationCount)
			}
			if m.cursor < m.offset || m.cursor >= m.offset+m.pageSize() {
				t.Fatal("jumped focus must remain on screen")
			}
		})
	}
	m := largeListModel(0)
	m = press(m, runes("100j100k100J"))
	if m.cursor != 0 || m.offset != 0 || len(m.selected) != 0 {
		t.Fatal("counted movement in an empty list must do nothing")
	}
}

func TestCountedNavigationCancellationAndInputModes(t *testing.T) {
	for _, test := range []struct {
		name string
		keys []tea.KeyMsg
	}{
		{name: "escape", keys: []tea.KeyMsg{runes("100"), {Type: tea.KeyEsc}}},
		{name: "horizontal navigation", keys: []tea.KeyMsg{runes("100l")}},
		{name: "help", keys: []tea.KeyMsg{runes("100?200"), {Type: tea.KeyEsc}}},
		{name: "search", keys: []tea.KeyMsg{runes("100/200j"), {Type: tea.KeyEsc}}},
		{name: "paste", keys: []tea.KeyMsg{runes("100"), {Type: tea.KeyRunes, Runes: []rune("200j"), Paste: true}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := largeListModel(250)
			for _, key := range test.keys {
				m = press(m, key)
			}
			m = press(m, runes("j"))
			if m.cursor != 1 || m.navigationCount != 0 {
				t.Fatalf("cursor = %d, pending = %d", m.cursor, m.navigationCount)
			}
		})
	}
	for _, state := range []string{"trash", "restore", "collect"} {
		t.Run(state, func(t *testing.T) {
			m := largeListModel(250)
			m = press(m, runes("100"))
			m.trashing, m.restoring, m.collecting = state == "trash", state == "restore", state == "collect"
			m = press(m, runes("200j"))
			if m.cursor != 0 || m.navigationCount != 0 {
				t.Fatal("busy file operations must ignore and clear counted navigation")
			}
			m.trashing, m.restoring, m.collecting = false, false, false
			m = press(m, runes("j"))
			if m.cursor != 1 {
				t.Fatal("ignored counts must not affect later navigation")
			}
		})
	}
	m := fixtureModel(t)
	m = press(m, runes("/100j"))
	if m.query != "100j" || !m.searching || m.navigationCount != 0 {
		t.Fatal("digits and j must remain ordinary search text")
	}
}

func TestCountedNavigationRespectsVisibleRows(t *testing.T) {
	m := largeListModel(250)
	m.query = "photo-000"
	m.filterVisible("")
	m = press(m, runes("100j"))
	if len(m.visible) != 100 || m.cursor != 99 || len(m.selected) != 0 {
		t.Fatal("jumps must stay within the filtered list without selecting rows")
	}
	m = press(m, runes("100"))
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.query != "photo-000" || len(m.visible) != 100 {
		t.Fatal("cancelling a count must preserve the current filter")
	}
}

func TestPreviewCountedNavigation(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	m.previewProcess = &previewProcess{}
	for _, key := range []string{"2", "space", "j"} {
		m, _ = sendPreviewKey(m, key)
	}
	if m.cursor != 2 || len(m.selected) != 0 || m.previewPath != m.focusedPath() {
		t.Fatal("preview jumps must move focus and update the preview without selecting")
	}
	m, _ = sendPreviewKey(m, "k")
	if m.cursor != 1 || m.previewPath != m.focusedPath() {
		t.Fatal("preview must return to single-step navigation after a jump")
	}
	m, _ = sendPreviewKey(m, "2")
	next, _ := m.Update(previewEvent{Type: "closed", ID: m.previewID, process: m.previewProcess})
	m = press(next.(model), runes("k"))
	if m.cursor != 0 || m.navigationCount != 0 {
		t.Fatal("closing the preview must clear any pending count")
	}
}
