package app

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func clickHeading(t *testing.T, m model, label string) model {
	t.Helper()
	header := strings.Split(ansi.Strip(m.View()), "\n")[fileListTop-1]
	index := strings.Index(header, label)
	if index < 0 {
		t.Fatalf("missing heading %q in %q", label, header)
	}
	x := ansi.StringWidth(header[:index])
	return mouse(m, x, fileListTop-1, tea.MouseButtonLeft, tea.MouseActionPress)
}

func TestHeaderSortTogglesEveryColumnAndPreservesFocus(t *testing.T) {
	m := fixtureModel(t)
	for i := range m.files {
		m.files[i].modified = time.Unix(int64(i), 0)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeySpace})
	m = press(m, runes("p"))
	focus, previewID := m.focusedPath(), m.previewID
	for _, test := range []struct {
		heading string
		mode    sortMode
		first   string
		arrow   string
	}{
		{"大小", sizeAscending, "tiny.mp4", "↑"},
		{"大小", sizeDescending, "large.mp4", "↓"},
		{"文件名", nameAscending, "large.mp4", "↑"},
		{"文件名", nameDescending, "tiny.mp4", "↓"},
		{"修改日期", modifiedDescending, "tiny.mp4", "↓"},
		{"修改日期", modifiedAscending, "large.mp4", "↑"},
	} {
		m = clickHeading(t, m, test.heading)
		if m.sort != test.mode || m.files[m.visible[0]].name != test.first {
			t.Fatalf("%s: sort=%v first=%s", test.heading, m.sort, m.files[m.visible[0]].name)
		}
		if m.focusedPath() != focus || !m.selected[focus] || len(m.selected) != 1 || m.previewID != previewID || !m.previewOpen {
			t.Fatal("sorting should preserve focus, selection and preview")
		}
		header := strings.Split(ansi.Strip(m.View()), "\n")[fileListTop-1]
		if !strings.Contains(header, test.heading+" "+test.arrow) {
			t.Fatalf("missing direction in header: %s", header)
		}
	}
}

func TestHeaderSortInNarrowAndFilteredViews(t *testing.T) {
	for _, width := range []int{48, 60, 83, 84, 100} {
		m := fixtureModel(t)
		m.width = width
		m.query, m.searching = ".mp4", true
		m.rebuildVisible("")
		m = clickHeading(t, m, "文件名")
		m = clickHeading(t, m, "文件名")
		if m.sort != nameDescending || m.searching || m.query != ".mp4" || len(m.visible) != 2 {
			t.Fatalf("width %d: filtered header sorting failed", width)
		}
		if m.files[m.visible[0]].name != "tiny.mp4" {
			t.Fatal("filtered results did not reorder")
		}
		m = clickHeading(t, m, "大小")
		if m.sort != sizeDescending {
			t.Fatal("switching to size should default to descending")
		}
		header := strings.Split(ansi.Strip(m.View()), "\n")[fileListTop-1]
		if strings.Contains(header, "修改日期") != (width >= 84) {
			t.Fatal("date visibility should match the click layout")
		}
	}
}

func TestKeyboardSortCyclesAllSixModes(t *testing.T) {
	m := fixtureModel(t)
	seen := make(map[sortMode]bool)
	for i := sortMode(0); i < sortModeCount; i++ {
		seen[m.sort] = true
		m = press(m, runes("s"))
	}
	if len(seen) != 6 || m.sort != sizeDescending {
		t.Fatal("s must visit all six modes and wrap to the default")
	}
}

func TestSelectionAliasesAndDDeletion(t *testing.T) {
	for _, key := range []tea.KeyMsg{runes(" "), {Type: tea.KeyTab}} {
		m := fixtureModel(t)
		m = press(m, key)
		if len(m.selected) != 1 || m.previewOpen {
			t.Fatal("selection shortcut must select without previewing")
		}
		m = press(m, key)
		if len(m.selected) != 0 {
			t.Fatal("selection shortcut must toggle off")
		}
	}
	m := fixtureModel(t)
	m = press(m, runes("hl"))
	if len(m.selected) != 0 {
		t.Fatal("h/l must not select entries")
	}
	m.scanning = true
	next, cmd := m.Update(runes("d"))
	if cmd != nil || next.(model).trashing {
		t.Fatal("d must wait for scanning just like Backspace")
	}
	m.scanning = false
	next, cmd = m.Update(runes("d"))
	if cmd == nil || !next.(model).trashing {
		t.Fatal("d must schedule the native Trash operation")
	}
	m = fixtureModel(t)
	m = press(m, runes("/"))
	m = press(m, runes("l d p"))
	if m.query != "l d p" || m.previewOpen || m.trashing || len(m.selected) != 0 {
		t.Fatal("search text must not execute shortcuts")
	}
}
