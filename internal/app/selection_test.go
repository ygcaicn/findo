package app

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestSelectionNavigationIncludesStartAndDestination(t *testing.T) {
	for _, test := range []struct {
		key      tea.KeyType
		start    int
		end      int
		selected []int
	}{
		{tea.KeyShiftDown, 0, 1, []int{0, 1}},
		{tea.KeyShiftUp, 2, 1, []int{1, 2}},
		{tea.KeyShiftRight, 0, 1, []int{0, 1}},
		{tea.KeyShiftLeft, 2, 1, []int{1, 2}},
		{tea.KeyShiftHome, 2, 0, []int{0, 1, 2}},
		{tea.KeyShiftEnd, 0, 2, []int{0, 1, 2}},
	} {
		t.Run(tea.KeyMsg{Type: test.key}.String(), func(t *testing.T) {
			m := fixtureModel(t)
			m.cursor = test.start
			m = press(m, tea.KeyMsg{Type: test.key})
			if m.cursor != test.end || len(m.selected) != len(test.selected) {
				t.Fatalf("cursor=%d selected=%v", m.cursor, m.selected)
			}
			for _, index := range test.selected {
				if !m.selected[m.files[index].path] {
					t.Fatalf("file %d was not selected", index)
				}
			}
		})
	}
}

func TestSelectionNavigationIsAdditiveAndStopsAtEdges(t *testing.T) {
	m := fixtureModel(t)
	for range 5 {
		m = press(m, tea.KeyMsg{Type: tea.KeyShiftDown})
	}
	for range 5 {
		m = press(m, tea.KeyMsg{Type: tea.KeyShiftUp})
	}
	if m.cursor != 0 || len(m.selected) != 3 {
		t.Fatal("repetition and reversing direction must keep every visited file selected")
	}
	m = fixtureModel(t)
	m = press(m, tea.KeyMsg{Type: tea.KeyDown})
	if m.cursor != 1 || len(m.selected) != 0 {
		t.Fatal("ordinary navigation must not select")
	}
}

func TestSelectionNavigationRespectsFilterAndHiddenSelections(t *testing.T) {
	for _, hiddenSelected := range []bool{false, true} {
		m := fixtureModel(t)
		hidden := m.files[1].path
		if hiddenSelected {
			m.selected[hidden] = true
		}
		m.query = ".mp4"
		m.rebuildVisible("")
		m = press(m, tea.KeyMsg{Type: tea.KeyShiftEnd})
		if !m.selected[m.files[0].path] || !m.selected[m.files[2].path] || m.selected[hidden] != hiddenSelected {
			t.Fatal("selection must affect only visible rows and preserve hidden selections")
		}
	}
	m := fixtureModel(t)
	m.query = "no matches"
	m.rebuildVisible("")
	m = press(m, tea.KeyMsg{Type: tea.KeyShiftEnd})
	if m.cursor != 0 || len(m.selected) != 0 {
		t.Fatal("selection in an empty list must do nothing")
	}
}

func TestSelectionNavigationIsIgnoredDuringSearchOrFileOperations(t *testing.T) {
	for _, state := range []string{"search", "trash", "restore", "help"} {
		t.Run(state, func(t *testing.T) {
			m := fixtureModel(t)
			m.searching = state == "search"
			m.trashing = state == "trash"
			m.restoring = state == "restore"
			m.help = state == "help"
			m = press(m, tea.KeyMsg{Type: tea.KeyShiftDown})
			if m.cursor != 0 || len(m.selected) != 0 {
				t.Fatal("selection must respect search, help, and file operation guards")
			}
		})
	}
}

func TestPreviewSelectionNavigationFollowsCursor(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	m.previewProcess = &previewProcess{}
	m, _ = sendPreviewKey(m, "shift+down")
	if m.cursor != 1 || len(m.selected) != 2 || m.previewPath != m.files[1].path {
		t.Fatal("preview selection must select the traversed rows and follow the cursor")
	}
	m, _ = sendPreviewKey(m, "shift+up")
	if m.cursor != 0 || len(m.selected) != 2 {
		t.Fatal("reversing preview selection must not toggle files off")
	}
	m, _ = sendPreviewKey(m, "shift+end")
	if m.cursor != 2 || len(m.selected) != 3 || m.previewPath != m.files[2].path {
		t.Fatal("selection to the end must include all visible rows")
	}
}

func TestShiftJKSelectsInTerminalAndPreview(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("JJ"))
	if m.cursor != 2 || len(m.selected) != 3 {
		t.Fatal("terminal Shift+J repeats must select each visited row")
	}
	m = press(m, runes("K"))
	if m.cursor != 1 || len(m.selected) != 3 {
		t.Fatal("Shift+K must move up without toggling selected rows off")
	}
	m = fixtureModel(t)
	m = press(m, runes("p"))
	m.previewProcess = &previewProcess{}
	m, _ = sendPreviewKey(m, "J")
	m, _ = sendPreviewKey(m, "J")
	m, _ = sendPreviewKey(m, "K")
	if m.cursor != 1 || len(m.selected) != 3 || m.previewPath != m.files[1].path {
		t.Fatal("native Shift+J/K must share the terminal's selection behavior")
	}
}
