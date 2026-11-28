package app

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestLanguageSelectionAndHelp(t *testing.T) {
	defer func() { _ = setLanguage("zh-CN") }()
	for _, test := range []struct{ code, word string }{{"en", "Usage:"}, {"zh-CN", "用法："}, {"zh-TW", "用法："}} {
		var output bytes.Buffer
		_, done, err := parseOptions([]string{"--lang", test.code, "--help"}, &output)
		if err != nil || !done || !strings.Contains(output.String(), test.word) {
			t.Fatalf("%s: %s %v", test.code, output.String(), err)
		}
	}
	t.Setenv("FINDO_LANG", "en")
	var output bytes.Buffer
	_, _, err := parseOptions([]string{"--help"}, &output)
	if err != nil || !strings.Contains(output.String(), "Usage:") {
		t.Fatal("auto should honor FINDO_LANG")
	}
	if _, _, err := parseOptions([]string{"--lang", "not-a-language"}, io.Discard); err == nil {
		t.Fatal("unsupported language accepted")
	}
}
func TestLocalizedViewPreservesUserNamesAndColumnOrder(t *testing.T) {
	defer func() { _ = setLanguage("zh-CN") }()
	_ = setLanguage("en")
	m := fixtureModel(t)
	m.width = 120
	m.files[0].name = "文件与目录.pdf"
	m.files[0].presentation = basePresentation(m.files[0])
	m.rebuildVisible("")
	lines := strings.Split(m.View(), "\n")
	header := lines[fileListTop-1]
	if strings.Contains(header, "Icons") || strings.Index(header, "Size") >= strings.Index(header, "Modified") || strings.Index(header, "Modified") >= strings.Index(header, "Name") {
		t.Fatalf("wrong columns: %s", header)
	}
	if !strings.Contains(m.View(), "文件与目录.pdf") || strings.Contains(m.View(), "Scan complete") {
		t.Fatal("user data must be preserved and successful scan notice omitted")
	}
	if !strings.Contains(m.View(), "Find") {
		t.Fatal("English UI missing")
	}
	_ = setLanguage("zh-TW")
	if !strings.Contains(m.View(), "預覽") {
		t.Fatal("traditional Chinese UI missing")
	}
}
func TestNativePreviewStatusIsConcise(t *testing.T) {
	m := fixtureModel(t)
	m.previewOpen = true
	m.previewPath = m.focusedPath()
	process := &previewProcess{}
	m.previewProcess = process
	next, _ := m.updatePreview(previewEvent{process: process, Type: "ready", ID: m.previewID, Path: m.previewPath})
	m = next.(model)
	if strings.Contains(m.status, "j/k") || strings.Contains(m.status, "选中") {
		t.Fatalf("preview status contains shortcut hints: %s", m.status)
	}
}
func TestTranslationFormatPlaceholders(t *testing.T) {
	pattern := regexp.MustCompile("%(?:\\[[0-9]+\\])?[-+# .0-9]*[a-zA-Z%]")
	for _, file := range []string{"locales/en.json", "locales/zh-TW.json"} {
		data, err := localeFiles.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		catalog := map[string]string{}
		if err := json.Unmarshal(data, &catalog); err != nil {
			t.Fatal(err)
		}
		for source, target := range catalog {
			if strings.Join(pattern.FindAllString(source, -1), "|") != strings.Join(pattern.FindAllString(target, -1), "|") {
				t.Errorf("%s changed format placeholders for %q", file, source)
			}
		}
	}
}
func TestLargeListStatisticsStayConsistent(t *testing.T) {
	m := largeListModel(12000)
	m = press(m, runes("a"))
	m = press(m, runes("/photo-000"))
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.selected) != 12000 || len(m.visible) != 100 {
		t.Fatal("filter must preserve hidden selections")
	}
	view := m.View()
	if !strings.Contains(view, "含隐藏 11900") {
		t.Fatal("cached selection statistics must include hidden selections")
	}
}
