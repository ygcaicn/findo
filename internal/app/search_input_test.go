package app

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestSearchEditingAtCursor(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("/.mp4 backup"))
	m = press(m, tea.KeyMsg{Type: tea.KeyHome})
	m = press(m, runes("!"))
	if m.query != "!.mp4 backup" || m.searchCursor != 1 {
		t.Fatal("insert must occur at cursor")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEnd})
	m = press(m, tea.KeyMsg{Type: tea.KeyLeft})
	m = press(m, tea.KeyMsg{Type: tea.KeyBackspace})
	m = press(m, tea.KeyMsg{Type: tea.KeyDelete})
	if m.query != "!.mp4 back" {
		t.Fatalf("backspace/delete edited wrong position: %q", m.query)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlA})
	m = press(m, tea.KeyMsg{Type: tea.KeyDelete})
	if m.query != ".mp4 back" {
		t.Fatal(m.query)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlE})
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlW})
	if m.query != ".mp4 " {
		t.Fatalf("word deletion: %q", m.query)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.query != "" || m.searching || len(m.files) != 3 {
		t.Fatal("cancel must restore saved search without operating on files")
	}
}
func TestSearchCursorUsesGraphemeBoundaries(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("/中文👨‍👩‍👧‍👦e\u0301"))
	m = press(m, tea.KeyMsg{Type: tea.KeyLeft})
	if m.query[m.searchCursor:] != "e\u0301" {
		t.Fatal("combining marks split by cursor")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if m.query != "中文e\u0301" {
		t.Fatalf("emoji grapheme split by backspace: %q", m.query)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyHome})
	m = press(m, tea.KeyMsg{Type: tea.KeyRight})
	if m.searchCursor != len("中") {
		t.Fatal("Chinese cursor offset is not a character boundary")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyDelete})
	if m.query != "中e\u0301" || !utf8.ValidString(m.query) {
		t.Fatal("delete must retain valid UTF-8")
	}
}
func TestCursorNavigationDoesNotRefilterOrResetListFocus(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("/.mp4"))
	m.cursor = 1
	before := m.visible
	for _, key := range []tea.KeyMsg{{Type: tea.KeyLeft}, {Type: tea.KeyHome}, {Type: tea.KeyEnd}, {Type: tea.KeyCtrlA}, {Type: tea.KeyCtrlE}} {
		m = press(m, key)
		if m.cursor != 1 || &m.visible[0] != &before[0] {
			t.Fatal("cursor navigation must leave list filter and focus intact")
		}
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyHome})
	m = press(m, runes("large "))
	if len(m.visible) != 1 || m.files[m.visible[0]].name != "large.mp4" {
		t.Fatal("editing should update results")
	}
}
func TestSearchViewportKeepsCaretVisible(t *testing.T) {
	m := model{query: strings.Repeat("中文", 80) + ".pdf", searchCursor: len(strings.Repeat("中文", 80))}
	for _, width := range []int{12, 48, 84} {
		text := m.searchInputView(width)
		if strings.Contains(text, "▏") || ansi.StringWidth(text) > width || !utf8.ValidString(text) {
			t.Fatalf("invalid viewport at %d: %q", width, text)
		}
	}
	m.searchCursor = 0
	if !strings.HasPrefix(ansi.Strip(m.searchInputView(20)), "/ 中") {
		t.Fatal("caret should render at the beginning")
	}
}

func TestSimpleSuffixGlobRetainsUnicodeCaseFolding(t *testing.T) {
	query, err := parseListSearch("match:*.s")
	if err != nil {
		t.Fatal(err)
	}
	if !query.matches(fileEntry{path: "/unicode/name.ſ"}) {
		t.Fatal("suffix acceleration must retain Unicode simple-fold semantics")
	}
}

func TestSearchPastedKeyNamesRemainText(t *testing.T) {
	for _, text := range []string{"left", "right", "home", "end", "delete", "enter", "ctrl+c"} {
		m := fixtureModel(t)
		m = press(m, runes("/"))
		m = press(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true})
		if m.query != text || !m.searching || m.searchCursor != len(text) {
			t.Fatalf("pasted key name must be literal: %q", text)
		}
	}
}

func TestSearchHistoryRestoresDraftAndQueryDetail(t *testing.T) {
	m := fixtureModel(t)
	for _, query := range []string{".mp4", ".pdf"} {
		m = press(m, runes("/"))
		m = press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
		m = press(m, runes(query))
		m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	}
	m = press(m, runes("/"))
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	m = press(m, runes("draft"))
	m = press(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.query != ".pdf" {
		t.Fatal(m.query)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.query != ".mp4" {
		t.Fatal(m.query)
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyDown})
	m = press(m, tea.KeyMsg{Type: tea.KeyDown})
	if m.query != "draft" {
		t.Fatal("draft lost")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.View(), "Query: .pdf") || strings.Contains(m.View(), " · /.pdf") {
		t.Fatal("query belongs in focused-file detail")
	}
}
func TestSearchCaretDoesNotInsertACharacter(t *testing.T) {
	m := model{query: "ab中文cd", searchCursor: len("ab")}
	if got := ansi.Strip(m.searchInputView(80)); got != "/ ab中文cd" {
		t.Fatalf("caret shifted input: %q", got)
	}
}
