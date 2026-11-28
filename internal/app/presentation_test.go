package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestBuiltinFormatsAndProjectMetadata(t *testing.T) {
	home, root, _ := queryFixture(t)
	writeFixture(t, root, "web/package.json", `{"name":"@team/web-console"}`)
	node := writeFixture(t, root, "web/node_modules/lib/code.js", "dependency")
	writeFixture(t, root, "python/pyproject.toml", "[project]\nname = \"speech-lab\"\n")
	venv := writeFixture(t, root, "python/.venv/pyvenv.cfg", "environment")
	writeFixture(t, root, "rust/Cargo.toml", "[package]\nname = \"audio-tools\"\n")
	rust := writeFixture(t, root, "rust/target/debug/bin", "binary")
	opts, result := scanQueryOptions(t, root, "--icons", "emoji", "-q", "rule:node_modules or rule:venv or rule:rust or rule:doc or rule:photo")
	want := map[string]struct{ name, icon string }{
		filepath.Dir(filepath.Dir(node.path)):    {"@team/web-console", "📦"},
		filepath.Dir(venv.path):                  {"speech-lab", "🐍"},
		filepath.Dir(filepath.Dir(rust.path)):    {"audio-tools", "🦀"},
		filepath.Join(root, "docs/report.pdf"):   {"report.pdf", "📕"},
		filepath.Join(root, "photos/camera.JPG"): {"camera.JPG", "🖼️"},
	}
	for _, file := range result.files {
		if expected, ok := want[file.path]; ok {
			if file.presentation.name != expected.name || file.presentation.icon != expected.icon {
				t.Errorf("%s: got %+v, want %s %s", file.path, file.presentation, expected.icon, expected.name)
			}
			delete(want, file.path)
		}
	}
	if len(want) > 0 {
		t.Fatalf("expected display entries missing: %+v", want)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	next, _ := m.Update(result)
	m = next.(model)
	if err := os.Remove(filepath.Join(root, "web/package.json")); err != nil {
		t.Fatal(err)
	}
	m = press(m, runes("/rule:node_modules"))
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.visible) != 1 || m.files[m.visible[0]].presentation.name != "@team/web-console" {
		t.Fatal("list filtering must preserve metadata snapshots")
	}
	_ = home
}
func TestCustomIconsTemplatesAndTerminalWidths(t *testing.T) {
	home, root, files := queryFixture(t)
	path := configFixture(t, home, "display.yaml", `version: 1
classifiers:
  pdf:
    display:
      icon: "📑📕👨‍👩‍👧‍👦"
      badges: [rebuildable]
      name: "{entry.stem}"
      secondary: "{entry.name}"
      tip: "文档：{entry.name}"
badges:
  rebuildable:
    icon: "♻️"
`)
	opts, result := scanQueryOptions(t, root, "--rules-file", path, "--icons", "emoji", "-q", "rule:doc")
	assertScanPaths(t, result, []string{files["pdf"].path})
	entry := result.files[0]
	if entry.name != "report.pdf" || entry.path != files["pdf"].path || entry.presentation.name != "report" || entry.presentation.tip != "文档：report.pdf" {
		t.Fatalf("presentation must not rename the real entry: %+v", entry)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	next, _ := m.Update(result)
	m = next.(model)
	for _, width := range []int{48, 60, 84, 100, 160} {
		m.width = width
		view := ansi.Strip(m.View())
		if !strings.Contains(view, "📑📕👨‍👩‍👧‍👦♻️") {
			t.Fatalf("multiple graphemes or badges were lost at %d: %s", width, view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("overflow at %d: %s", width, line)
			}
		}
		if count := len(strings.Split(view, "\n")); count != m.height {
			t.Fatalf("view height=%d want %d", count, m.height)
		}
	}
	m.opts.icons = "text"
	if view := ansi.Strip(m.View()); strings.Contains(view, "📑") || !strings.Contains(view, "PDF*") {
		t.Fatal("text fallback must replace emoji markers")
	}
	m.opts.icons = "none"
	if strings.Contains(ansi.Strip(m.View()), "图标") {
		t.Fatal("none should remove icon column")
	}
}
func TestUserClassifiersOverrideStylesAndMergeBadges(t *testing.T) {
	home, root, _ := queryFixture(t)
	writeFixture(t, root, "app/package.json", `{"name":"sample"}`)
	writeFixture(t, root, "app/node_modules/lib/a.js", "code")
	path := configFixture(t, home, "priority.yaml", `version: 1
classifiers:
  z-override:
    when: "rule:node_modules"
    priority: 100
    display: {icon: "🟩📦", badges: [shared], name: "自定义 {project.name}"}
`)
	opts, result := scanQueryOptions(t, root, "--rules-file", path, "-q", "rule:node_modules")
	if len(result.files) != 1 {
		t.Fatal(result)
	}
	file := result.files[0]
	if file.presentation.name != "自定义 sample" || file.presentation.icon != "🟩📦" ||
		!containsString(file.presentation.badges, "rebuildable") || !containsString(file.presentation.badges, "shared") {
		t.Fatalf("custom style should win while badges merge: %+v", file.presentation)
	}
	if marks := opts.presentation.marks(file, "emoji"); marks != "🟩📦🧹👥" {
		t.Fatalf("merged marker order: %s", marks)
	}
}
func TestDisplayValidationAndFallback(t *testing.T) {
	home, root, _ := queryFixture(t)
	for _, contents := range []string{
		"version: 1\nclassifiers:\n  a:\n    when: type:f\n    display: {name: '{unknown}'}\n",
		"version: 1\nclassifiers:\n  a:\n    when: type:f\n    display: {badges: [missing]}\n",
		"version: 1\nclassifiers:\n  a:\n    when: type:f\n    project: {resolver: shell}\n",
	} {
		path := configFixture(t, home, "invalid-display.yaml", contents)
		if _, _, err := parseOptions([]string{root, "--rules-file", path}, nil); err == nil {
			t.Fatal("invalid presentation accepted")
		}
	}
	path := configFixture(t, home, "fallback.yaml", `version: 1
classifiers:
  custom:
    when: "rule:doc"
    display:
      name: "{project.name}"
      fallback: "{entry.stem}"
`)
	_, result := scanQueryOptions(t, root, "--rules-file", path, "-q", "rule:doc")
	if len(result.files) != 1 || result.files[0].presentation.name != "report" {
		t.Fatal("name fallback must work without project metadata")
	}
}
func TestDefaultUserConfigurationAndExplicitRuleOverride(t *testing.T) {
	home, root, files := queryFixture(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	path := configFixture(t, home, ".config/findo/rules.yaml", `version: 1
rules:
  personal:
    query: "rule:photo"
classifiers:
  photo:
    display: {icon: "🌄"}
`)
	opts, result := scanQueryOptions(t, root, "-q", "rule:personal")
	assertScanPaths(t, result, []string{files["photo"].path})
	if len(opts.configFiles) != 3 || opts.configFiles[2] != path || result.files[0].presentation.icon != "🌄" {
		t.Fatal("default user config was not applied")
	}
	override := configFixture(t, home, "override.json", `{"version":1,"rules":{"photo":{"override":true,"query":"match:*.pdf"}}}`)
	_, result = scanQueryOptions(t, root, "--rules-file", override, "-q", "rule:photo")
	assertScanPaths(t, result, []string{files["pdf"].path})
}
func TestPreviewStateSurvivesRename(t *testing.T) {
	base := t.TempDir()
	frame := &previewFrame{X: 100, Y: 200, Width: 640, Height: 480}
	legacy := filepath.Join(base, "fileclean", "preview-window.json")
	target := filepath.Join(base, "findo", "preview-window.json")
	if err := savePreviewFrame(legacy, frame); err != nil {
		t.Fatal(err)
	}
	if loaded := loadPreviewFrame(target); loaded == nil || *loaded != *frame {
		t.Fatal("rename must recover legacy geometry")
	}
	newFrame := *frame
	newFrame.Width = 800
	if err := savePreviewFrame(target, &newFrame); err != nil {
		t.Fatal(err)
	}
	if loaded := loadPreviewFrame(target); loaded == nil || *loaded != newFrame {
		t.Fatal("new state must take precedence")
	}
}
