package main

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func fixtureModel(t *testing.T) model {
	t.Helper()
	root := t.TempDir()
	m := newModel(options{root: root})
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	files := []fileEntry{
		writeFixture(t, root, "large.mp4", "12345"),
		writeFixture(t, root, "nested/small.txt", "12"),
		writeFixture(t, root, "tiny.mp4", "1"),
	}
	updated, _ := m.Update(scanResult{files: files, bytes: 8})
	return updated.(model)
}

func press(m model, key tea.KeyMsg) model {
	next, _ := m.Update(key)
	return next.(model)
}

func runes(value string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)}
}

func TestSelectionFilteringAndTrashTargets(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, tea.KeyMsg{Type: tea.KeyTab})
	m = press(m, tea.KeyMsg{Type: tea.KeyDown})
	m = press(m, tea.KeyMsg{Type: tea.KeyTab})
	m = press(m, runes("/"))
	m = press(m, runes("tiny"))
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.visible) != 1 || len(m.selected) != 2 {
		t.Fatalf("visible = %v, selected = %v", m.visible, m.selected)
	}
	if targets := m.trashTargets(); len(targets) != 2 || targets[0].name != "large.mp4" || targets[1].name != "small.txt" {
		t.Fatalf("hidden selections must be included: %+v", targets)
	}
	if !strings.Contains(ansi.Strip(m.View()), "含隐藏 2") {
		t.Fatal("must disclose hidden selected files")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.query != "" || len(m.selected) != 0 || len(m.trashTargets()) != 1 {
		t.Fatal("Esc should clear query, then selections; no selection targets focus")
	}
}

func TestSearchBackspaceNeverDeletesFiles(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("/"))
	m = press(m, runes("电影"))
	m = press(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if m.query != "电" || m.trashing || len(m.files) != 3 {
		t.Fatalf("unexpected search state: %+v", m)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.query != "" || m.searching || len(m.visible) != 3 {
		t.Fatal("Esc must restore the previous query")
	}
}

func TestCoalescedTypingAndPastedShortcuts(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("jj"))
	if m.cursor != 2 {
		t.Fatal("coalesced navigation should process each key")
	}
	m = press(m, runes("/tiny"))
	if !m.searching || m.query != "tiny" || len(m.visible) != 1 {
		t.Fatalf("coalesced search: query = %q, searching = %v", m.query, m.searching)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q"), Paste: true})
	if cmd != nil {
		t.Fatal("pasted shortcuts must not execute")
	}
}

func TestToggleAllAffectsOnlyVisibleFiles(t *testing.T) {
	m := fixtureModel(t)
	m.query = ".mp4"
	m.rebuildVisible("")
	m = press(m, runes("a"))
	if len(m.selected) != 2 {
		t.Fatalf("selected = %v", m.selected)
	}
	m = press(m, runes("a"))
	if len(m.selected) != 0 {
		t.Fatal("second a should deselect visible files")
	}
}

func TestPartialTrashFailureRetainsFailedFiles(t *testing.T) {
	m := fixtureModel(t)
	m.toggleAllVisible()
	success, failure := m.files[0].path, m.files[1].path
	m.trashing = true
	m.applyTrashResult(trashResult{removed: []string{success}, failures: []fileFailure{{failure, errors.New("denied")}}})
	if m.trashing || len(m.files) != 2 || len(m.selected) != 2 || m.selected[success] || !m.selected[failure] || !m.statusErr {
		t.Fatalf("unexpected partial result: %+v", m)
	}
	if !strings.Contains(m.status, "失败 1") {
		t.Fatalf("status = %q", m.status)
	}
}

func TestCleanupTotalsSurviveRefreshAndSkipFailures(t *testing.T) {
	m := fixtureModel(t)
	a, b := m.files[0].path, m.files[1].path
	m.applyTrashResult(trashResult{removed: []string{a}, sizes: map[string]int64{a: 2048}, failures: []fileFailure{{b, errors.New("denied")}}})
	if m.trashedCount != 1 || m.trashedBytes != 2048 {
		t.Fatal("only successful files and their latest sizes should count")
	}
	m.applyTrashResult(trashResult{removed: []string{a}})
	if m.trashedCount != 1 || m.trashedBytes != 2048 {
		t.Fatal("duplicate results must not count twice")
	}
	next, _ := m.Update(scanResult{files: append([]fileEntry(nil), m.files...)})
	m = next.(model)
	m.applyTrashResult(trashResult{removed: []string{b}, sizes: map[string]int64{b: 4096}})
	if m.trashedCount != 2 || m.trashedBytes != 6144 {
		t.Fatal("refresh must preserve totals and successful retries must add to them")
	}
	if summary := m.cleanupSummary(); !strings.Contains(summary, "2 个文件") || !strings.Contains(summary, "6.0 KiB") {
		t.Fatalf("unexpected exit summary: %s", summary)
	}
}

func TestTrashAllAndRefreshSelection(t *testing.T) {
	m := fixtureModel(t)
	m.toggleAllVisible()
	removed := []string{m.files[0].path, m.files[1].path, m.files[2].path}
	m.applyTrashResult(trashResult{removed: removed})
	if len(m.files) != 0 || len(m.visible) != 0 || len(m.selected) != 0 || m.cursor != 0 || m.offset != 0 {
		t.Fatal("empty state after deletion is invalid")
	}
	m = fixtureModel(t)
	m.toggleAllVisible()
	remaining := m.files[1]
	next, _ := m.Update(scanResult{files: []fileEntry{remaining}})
	m = next.(model)
	if len(m.selected) != 1 || !m.selected[remaining.path] {
		t.Fatal("refresh must prune vanished selections")
	}
}

func TestTrashWaitsForScanAndDefersQuit(t *testing.T) {
	m := fixtureModel(t)
	m.scanning = true
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m = next.(model)
	if cmd != nil || m.trashing {
		t.Fatal("must not trash during a scan")
	}
	m.scanning = false
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	m = next.(model)
	if cmd == nil || !m.trashing {
		t.Fatal("Backspace should schedule trash")
	}
	_, quit := m.Update(runes("q"))
	if quit != nil {
		t.Fatal("must wait for an in-flight trash result before quitting")
	}
}

func TestViewFitsTerminalAndSanitizesNames(t *testing.T) {
	m := fixtureModel(t)
	m.files[0].name = "报告\n\x1b[31m\t电影.mp4"
	for _, size := range [][2]int{{100, 28}, {84, 20}, {60, 16}, {48, 12}, {20, 5}} {
		m.width, m.height = size[0], size[1]
		view := ansi.Strip(m.View())
		lines := strings.Split(view, "\n")
		if len(lines) > m.height {
			t.Errorf("%v: %d lines exceed height", size, len(lines))
		}
		for _, line := range lines {
			if width := ansi.StringWidth(line); width > m.width {
				t.Errorf("%v: line width %d: %q", size, width, line)
			}
		}
	}
	if got := safeText("a\n\x1b\t\u202eb"); got != "a����b" {
		t.Fatalf("unsafe display text = %q", got)
	}
}
