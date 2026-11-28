package app

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestListSearchExpressions(t *testing.T) {
	for _, test := range []struct {
		query, path string
		want        bool
	}{
		{"", "/docs/report.pdf", true},
		{" \t ", "/docs/report.pdf", true},
		{"John's photo", "/media/John's photo.jpg", true},
		{"report final", "/docs/final report.pdf", true},
		{`"report final"`, "/docs/final report.pdf", false},
		{"!.gif", "/photos/image.GIF", false},
		{"!.gif", "/photos/image.jpg", true},
		{"(.mp4 or .pdf) !backup", "/videos/movie.mp4", true},
		{"(.mp4 or .pdf) !backup", "/docs/report.PDF", true},
		{"(.mp4 or .pdf) !backup", "/backup/report.pdf", false},
		{"(.mp4 or .pdf) !backup", "/docs/readme.txt", false},
		{`re:.*\.pdf or .pdf or match:*/log/*`, "/docs/report.pdf", true},
		{`re:.*\.pdf or .pdf or match:*/log/*`, "/app/log/nested/run.txt", true},
		{`re:.*\.pdf or .pdf or match:*/log/*`, "/app/cache/run.txt", false},
		{"!match:*/log/*", "/app/log/nested/run.txt", false},
		{"!match:*/log/*", "/app/catalog/run.txt", true},
		{".mp4 or .pdf !backup", "/backup/movie.mp4", true},
		{".mp4 or .pdf !backup", "/backup/report.pdf", false},
		{"!(.mp4 or (.pdf !backup))", "/backup/report.pdf", true},
		{"!(.mp4 or (.pdf !backup))", "/docs/report.pdf", false},
		{"!!(.mp4 or .pdf)", "/docs/report.pdf", true},
		{".mp4 OR .pdf", "/docs/report.pdf", true},
		{`"or"`, "/docs/report.pdf", true},
		{`'or'`, "/docs/report.pdf", true},
		{`\or`, "/docs/report.pdf", true},
		{`"!important"`, "/docs/!important.txt", true},
		{`\!important`, "/docs/!important.txt", true},
		{`\(final\)`, "/docs/(final).txt", true},
		{`report !"older export"`, "/docs/report older export.pdf", false},
		{`report !"older export"`, "/docs/report new export.pdf", true},
		{`report\ final`, "/docs/report final.pdf", true},
		{`foo!bar`, "/docs/foo!bar.txt", true},
		{"!node_modules !.pnpm-store", "/project/node_modules/image.png", false},
		{"!node_modules !.pnpm-store", "/project/.pnpm-store/pkg/image.png", false},
		{"!node_modules !.pnpm-store", "/project/photos/image.png", true},
		{"报告 最终", "/文档/最终报告.pdf", true},
		{"match:*/log/*.txt", "/project/log/a/b/c.TXT", false},
		{"match:*.pdf", "/docs/report.PDF", false},
		{"imath:*/log/*.txt", "/project/log/a/b/c.TXT", true},
		{"imath:*.pdf", "/docs/report.PDF", true},
		{"match:.pdf", "/docs/report.pdf", false},
		{"match:*/file?.[pt][dn][fg]", "/docs/file1.pdf", true},
		{"match:*/file?.[pt][dn][fg]", "/docs/file12.pdf", false},
		{"match:*/[a-c].txt", "/docs/b.txt", true},
		{"match:*/[!a-c].txt", "/docs/d.txt", true},
		{"match:*/[^a-c].txt", "/docs/b.txt", false},
		{`match:*/file\*.txt`, "/docs/file*.txt", true},
		{`match:*/file\*.txt`, "/docs/file1.txt", false},
		{`match:*/[a\-z].txt`, "/docs/-.txt", true},
		{`match:*/[a\-z].txt`, "/docs/b.txt", false},
		{`match:*/[\]].txt`, "/docs/].txt", true},
		{`match:"*/Screen Recording/*"`, "/videos/Screen Recording/movie.mov", true},
		{`match:*/[( ]file[) ].txt`, "/docs/(file).txt", true},
		{`(re:.*\.(pdf|mp4)$ or .txt) !backup`, "/docs/report.PDF", true},
		{`(re:.*\.(pdf|mp4)$ or .txt) !backup`, "/docs/reportXpdf", false},
		{`(re:.*\.(pdf|mp4)$ or .txt) !backup`, "/docs/report.pdf.old", false},
		{`re:"^/docs/(report|final) file\.pdf$"`, "/docs/final file.pdf", true},
		{`re:.*[( )]final[()].pdf$`, "/docs/(final).pdf", true},
		{`(re:.*[]()]final[()].pdf$)`, "/docs/(final).pdf", true},
		{`(re:.*[[:alpha:](]final[()].pdf$)`, "/docs/(final).pdf", true},
		{`(re:.*\(final\)\.pdf$)`, "/docs/(final).pdf", true},
		{`re:.*\.pdf`, "/docs/reportXpdf", false},
		{`re:(?-i)\.PDF$`, "/docs/report.pdf", false},
		{`re:(?-i)\.PDF$`, "/docs/report.PDF", true},
		{`re:^/docs/`, "/docs/report.pdf", true},
		{`re:^/docs/`, "/backup/docs/report.pdf", false},
	} {
		t.Run(test.query+"/"+test.path, func(t *testing.T) {
			query, err := parseListSearch(test.query)
			if err != nil {
				t.Fatal(err)
			}
			if got := query.matches(fileEntry{path: test.path}); got != test.want {
				t.Fatalf("%q matches %q = %v, want %v", test.query, test.path, got, test.want)
			}
		})
	}
}

func TestListSearchMatchesOnlyFullPath(t *testing.T) {
	info, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, directory := range []bool{false, true} {
		entry := fileEntry{path: "/actual/project/report.pdf", name: "metadata", label: "metadata", project: "metadata", category: "metadata", projectTitle: "metadata"}
		if directory {
			entry.info = info
		}
		for _, expression := range []string{"actual project", "match:/actual/*/*.pdf", `re:^/actual/project/.*\.pdf$`} {
			query, err := parseListSearch(expression)
			if err != nil || !query.matches(entry) {
				t.Fatalf("full path must match %q: %v", expression, err)
			}
		}
		for _, expression := range []string{"metadata", "match:*metadata*", "re:metadata"} {
			query, err := parseListSearch(expression)
			if err != nil || query.matches(entry) {
				t.Fatalf("metadata must not match %q: %v", expression, err)
			}
		}
	}
}

func TestListSearchInvalidExpressions(t *testing.T) {
	for _, expression := range []string{
		"!", "or", "or .pdf", ".pdf or", ".pdf or or .mp4", "(", "()", ")", "(.pdf", ".pdf)",
		`"unfinished`, `match:"unfinished`, `re:'unfinished`, `""`, "re:", "match:", `re:[`, `re:(abc`,
		`re:*`, `re:(?=abc)`, `word\`, `re:\`,
		strings.Repeat("!", 65) + ".pdf", strings.Repeat("(", 65) + ".pdf" + strings.Repeat(")", 65),
		strings.Repeat(".pdf ", 513), strings.Repeat("字", 8193),
	} {
		t.Run(expression, func(t *testing.T) {
			_, err := parseListSearch(expression)
			if err == nil || !strings.Contains(err.Error(), "字符") {
				t.Fatalf("expected positioned syntax error for %q: %v", expression, err)
			}
		})
	}
}

func TestListSearchHiddenSelectionsAndEscape(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("G /!tiny"))
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(ansi.Strip(m.View()), "含隐藏 1") || len(m.selected) != 1 {
		t.Fatal("filtering must preserve selections")
	}
	m = press(m, runes("/"))
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	m = press(m, runes("(.mp4 or .pdf) !large"))
	if len(m.visible) != 1 || m.files[m.visible[0]].name != "tiny.mp4" {
		t.Fatal("must apply valid expression during live editing")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.query != "!tiny" || len(m.visible) != 2 || len(m.selected) != 1 {
		t.Fatal("Esc must restore committed search and preserve selections")
	}
}

func TestListSearchInvalidInputKeepsLastValidFilter(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("/.mp4"))
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = press(m, runes("/"))
	m = press(m, tea.KeyMsg{Type: tea.KeySpace})
	m = press(m, runes("or"))
	if m.query != ".mp4 or" || m.searchError == nil || len(m.visible) != 2 {
		t.Fatal("incomplete expression must preserve the last valid result")
	}
	if !strings.Contains(ansi.Strip(m.View()), "搜索错误") {
		t.Fatal("search errors must be visible")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.searching {
		t.Fatal("Enter must not submit invalid expressions")
	}
	m = mouse(m, 3, fileListTop, tea.MouseButtonLeft, tea.MouseActionPress)
	if !m.searching || len(m.selected) != 0 {
		t.Fatal("mouse must not commit invalid expressions or operate on stale results")
	}
	m = mouse(m, 20, fileListTop-1, tea.MouseButtonLeft, tea.MouseActionPress)
	if !m.searching {
		t.Fatal("header must not commit invalid expressions")
	}
	updated, _ := m.Update(scanResult{files: []fileEntry{
		{path: "/new/readme.txt", name: "readme.txt"},
		{path: "/new/new.mp4", name: "new.mp4"},
	}})
	m = updated.(model)
	if len(m.visible) != 1 || m.focusedPath() != "/new/new.mp4" || m.searchError == nil {
		t.Fatal("refresh must filter new files with the last valid matcher")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.searching || m.query != ".mp4" || m.searchError != nil || len(m.visible) != 1 {
		t.Fatal("Esc must restore the committed query and clear the error")
	}
	m = press(m, runes("/"))
	m = press(m, runes(" !"))
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	if m.query != "" || m.searchError != nil || len(m.visible) != 2 {
		t.Fatal("Ctrl+U must clear the error and show all entries")
	}
}

func TestListSearchPreviewCannotCommitInvalidInput(t *testing.T) {
	m := fixtureModel(t)
	m.previewOpen = true
	process := &previewProcess{}
	m.previewProcess = process
	m = press(m, runes("/.mp4 or"))
	for _, key := range []string{"c", "d", "x", "s", "j"} {
		next, _ := m.updatePreview(previewEvent{process: process, Type: "key", Key: key})
		m = next.(model)
		if !m.searching || m.collecting || m.trashing || len(m.selected) != 0 || m.cursor != 0 {
			t.Fatal("preview shortcuts must not commit an invalid search")
		}
	}
}

func TestMisspelledSearchPrefixIsActionable(t *testing.T) {
	for _, query := range []string{"reule:wework", "rul:wework", "mtmie:-7"} {
		_, err := parseListSearch(query)
		if err == nil || !strings.Contains(err.Error(), ":") {
			t.Fatalf("misspelled operator became a literal search: %s", query)
		}
	}
	for _, query := range []string{"'reule:wework'", "https://example.com", "unknown:value", "time:value"} {
		if _, err := parseListSearch(query); err != nil {
			t.Fatalf("literal term rejected: %s: %v", query, err)
		}
	}
}
