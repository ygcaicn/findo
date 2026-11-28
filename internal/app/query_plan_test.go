package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func queryFixture(t *testing.T) (string, string, map[string]fileEntry) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	installOfficialRulesFixture(t)
	root := filepath.Join(home, "Downloads")
	files := map[string]fileEntry{}
	for key, path := range map[string]string{
		"pdf": "Downloads/docs/report.pdf", "photo": "Downloads/photos/camera.JPG",
		"av": "Downloads/video.av", "other": "Downloads/other.bin",
		"wpdf":   "Library/Containers/com.tencent.WeWorkMac/Data/Documents/Profiles/account/Caches/report.pdf",
		"wvideo": "Library/Containers/com.tencent.WeWorkMac/Data/Documents/Profiles/account/Caches/movie.mp4",
		"wav":    "Library/Containers/com.tencent.WeWorkMac/Data/Documents/Profiles/account/Caches/video.av",
	} {
		files[key] = writeFixture(t, home, path, "data")
	}
	return home, root, files
}
func scanQueryOptions(t *testing.T, args ...string) (options, scanResult) {
	t.Helper()
	opts, done, err := parseOptions(args, io.Discard)
	if err != nil || done {
		t.Fatalf("parse %v: done=%v %v", args, done, err)
	}
	result := opts.plan.scan(context.Background())
	return opts, initialFilterResult(t, opts, result)
}

func initialFilterResult(t *testing.T, opts options, result scanResult) scanResult {
	t.Helper()
	if opts.initialQuery != "" {
		m := newModel(opts)
		defer m.cancelScan()
		defer m.preview.Close()
		var filtered []fileEntry
		result.bytes = 0
		for _, file := range result.files {
			if m.searchFilter.matches(file) {
				filtered = append(filtered, file)
				result.bytes += file.size
			}
		}
		result.files = filtered
		result = collapseDirectoryEntries(result)
	}
	return result
}
func TestQuerySourcesAndBooleanBranches(t *testing.T) {
	home, root, files := queryFixture(t)
	for _, test := range []struct {
		expression string
		keys       []string
	}{
		{"rule:doc or " + filepath.Ext(files["av"].path) + " or rule:photo", []string{"pdf", "av", "photo"}},
		{"rule:media", []string{"photo"}},
		{"rule:wework", []string{"wpdf", "wvideo", "wav"}},
		{"!!rule:wework", []string{"wpdf", "wvideo", "wav"}},
		{"!(!rule:wework or .pdf)", []string{"wvideo", "wav"}},
		{"(rule:wework .pdf) or .av", []string{"wpdf", "av"}},
		{"rule:wework rule:doc", []string{"wpdf"}},
		{"!rule:wework", []string{"pdf", "photo", "av", "other"}},
		{"rule:doc or (rule:wework !.mp4)", []string{"pdf", "wpdf", "wav"}},
	} {
		t.Run(test.expression, func(t *testing.T) {
			_, result := scanQueryOptions(t, root, "-q", test.expression)
			var want []string
			for _, key := range test.keys {
				want = append(want, files[key].path)
			}
			assertScanPaths(t, result, want)
		})
	}
	// An exclusively fixed-path query ignores even unavailable input roots.
	_, result := scanQueryOptions(t, filepath.Join(home, "missing"), "-q", "rule:wework")
	assertScanPaths(t, result, []string{files["wpdf"].path, files["wvideo"].path, files["wav"].path})
}
func TestNativeFindConstrainsWholeQuery(t *testing.T) {
	_, root, files := queryFixture(t)
	opts, result := scanQueryOptions(t, root, "-iname", "*.mp4", "-q", "rule:doc or rule:wework")
	assertScanPaths(t, result, []string{files["wvideo"].path})
	var output bytes.Buffer
	if err := opts.plan.explain(&output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "-iname") || !strings.Contains(output.String(), "Profiles/account/Caches") {
		t.Fatalf("explanation must show native constraints and fixed source: %s", output.String())
	}
}
func TestQueryDirectoryAggregationAndTypeDisplay(t *testing.T) {
	_, root, _ := queryFixture(t)
	writeFixture(t, root, "app/.venv/pyvenv.cfg", "cfg")
	writeFixture(t, root, "app/.venv/icon.png", "abcde")
	writeFixture(t, root, ".pnpm-store/pkg/node_modules/keep.js", "store")
	opts, result := scanQueryOptions(t, root, "-q", "rule:venv or rule:photo")
	venv := filepath.Join(root, "app/.venv")
	assertScanPaths(t, result, []string{venv, filepath.Join(root, "photos/camera.JPG")})
	if result.bytes != 12 {
		t.Fatalf("whole directories must count once: %d", result.bytes)
	}
	for _, file := range result.files {
		if file.path == venv && (!file.isDirectory() || file.covered != 1) {
			t.Fatalf("directory must disclose covered child: %+v", file)
		}
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	updated, _ := m.Update(result)
	m = updated.(model)
	for _, width := range []int{48, 84, 120, 160} {
		m.width = width
		view := ansi.Strip(m.View())
		if strings.Contains(view, "图标") || !strings.Contains(view, "文件") || !strings.Contains(view, "目录") {
			t.Fatalf("type labels missing: %s", view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("overflow at %d: %s", width, line)
			}
		}
	}
	m = press(m, runes("/rule:photo"))
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.visible) != 1 || m.files[m.visible[0]].isDirectory() {
		t.Fatal("list rule predicate must only filter already scanned items")
	}
	_, result = scanQueryOptions(t, root, "-q", "rule:venv size:+4c")
	assertScanPaths(t, result, []string{venv}) // raw stat size and aggregate size differ.
	_, result = scanQueryOptions(t, root, "-q", "rule:venv size:+10c")
	assertScanPaths(t, result, nil)
	if err := os.Remove(filepath.Join(venv, "pyvenv.cfg")); err != nil {
		t.Fatal(err)
	}
	m = press(m, runes("/"))
	m = press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	m = press(m, runes("rule:venv"))
	if len(m.visible) != 1 || m.files[m.visible[0]].path != venv {
		t.Fatal("list rules must use the scan snapshot instead of reading deleted markers")
	}
}
func writeQueryRules(t *testing.T, definitions []map[string]any) string {
	t.Helper()
	data, err := json.Marshal(definitions)
	if err != nil {
		t.Fatal(err)
	}
	return writeFixture(t, t.TempDir(), "rules.json", string(data)).path
}
func TestNestedRulesAndCycleRejection(t *testing.T) {
	_, root, files := queryFixture(t)
	path := writeQueryRules(t, []map[string]any{
		{"id": "pictures", "name": "Pictures", "query": "rule:photo"},
		{"id": "useful", "name": "Useful", "query": "rule:pictures or rule:doc"},
	})
	_, result := scanQueryOptions(t, root, "--rules-file", path, "-q", "rule:useful !backup")
	assertScanPaths(t, result, []string{files["pdf"].path, files["photo"].path})
	for _, definitions := range [][]map[string]any{
		{{"id": "a", "name": "A", "query": "rule:a"}},
		{{"id": "a", "name": "A", "query": "rule:b"}, {"id": "b", "name": "B", "query": "!rule:a"}},
		{{"id": "a", "name": "A", "aliases": []string{"alias"}, "query": "rule:alias"}},
		{{"id": "a", "name": "A", "query": "rule:missing"}},
	} {
		path := writeQueryRules(t, definitions)
		if _, _, err := parseOptions([]string{root, "--rules-file", path, "-q", "rule:a"}, io.Discard); err == nil {
			t.Fatal("invalid or recursive rule graph must be rejected")
		}
	}
}
func TestQueryCLIFlagsAndExplain(t *testing.T) {
	root := t.TempDir()
	for _, flag := range []string{"--rule", "--include", "--exclude", "--type", "-x"} {
		if _, _, err := parseOptions([]string{root, flag, "doc"}, io.Discard); err == nil {
			t.Errorf("removed flag accepted: %s", flag)
		}
	}
	for _, args := range [][]string{
		{root, "-q", "size:bad"}, {root, "--query", "rule:missing"}, {root, "-q", "(.pdf or"},
	} {
		if _, _, err := parseOptions(args, io.Discard); err == nil {
			t.Fatalf("expected invalid query: %v", args)
		}
	}
	opts, _, err := parseOptions([]string{root, "-q", ".pdf", "--query", "size:+1G", "-iname", "*.pdf"}, io.Discard)
	if err != nil || !strings.Contains(opts.query, ") (") {
		t.Fatalf("repeated query must AND: %s %v", opts.query, err)
	}
	var output bytes.Buffer
	if err := Run([]string{root, "-q", "(.mp4 or .pdf) size:+1G !backup", "--explain"}, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "'-size'") || !strings.Contains(output.String(), "size:+1G") || !strings.Contains(output.String(), "-ipath") {
		t.Fatalf("size must be an initial list filter, with path discovery in find: %s", output.String())
	}
	// Explanation never creates the lazy collection directory.
	if _, err := os.Stat(opts.collectPath); !os.IsNotExist(err) {
		t.Fatal("explain created collect output")
	}
}

func testRuleQuery(names string) string {
	var parts []string
	for _, name := range strings.Split(names, ",") {
		parts = append(parts, "rule:"+strings.TrimSpace(name))
	}
	return strings.Join(parts, " or ")
}

func TestRepeatedRuleReferencesAreMemoized(t *testing.T) {
	presets := []appPreset{{ID: "base", Name: "Base", Query: ".never"}}
	for index := 1; index <= 20; index++ {
		previous := "base"
		if index > 1 {
			previous = fmt.Sprintf("layer%d", index-1)
		}
		presets = append(presets, appPreset{ID: fmt.Sprintf("layer%d", index), Name: "Layer", Query: "rule:" + previous + " or rule:" + previous})
	}
	catalog, err := newRuleCatalog(presets)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	catalog.queries["base"].node.match = func(entry searchEntry) bool { calls++; return false }
	if catalog.matches("layer20", searchEntry{full: "/fixture", folded: "/fixture"}) || calls != 1 {
		t.Fatalf("DAG rule evaluation must visit the base once, got %d", calls)
	}
	if _, err := newQueryPlan("rule:layer20", catalog, findQuery{}); err == nil {
		t.Fatal("excessive expansion must be rejected before scanning")
	}
}

func TestQueryCollectionExclusionPreservesRootSemantics(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	keep := writeFixture(t, root, "source/keep.pdf", "keep")
	direct := writeFixture(t, root, "collect/collected.pdf", "collected")
	nested := writeFixture(t, root, "collect/nested/keep.pdf", "nested")
	destination := filepath.Dir(direct.path)
	opts, _, err := parseOptions([]string{root, "-q", "rule:doc", "-c", destination}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	assertScanPaths(t, opts.plan.scan(context.Background(), destination), []string{keep.path})
	opts, _, err = parseOptions([]string{destination, "-q", "rule:doc", "-c", destination}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	assertScanPaths(t, opts.plan.scan(context.Background(), destination), []string{nested.path})
}
func TestCustomProjectRulePathsApplyToNegation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inside := writeFixture(t, root, "workspace/app/build/inside.o", "obj")
	outside := writeFixture(t, root, "other/app/build/outside.o", "obj")
	path := writeQueryRules(t, []map[string]any{{
		"id": "project-build", "name": "Project build",
		"rules": []map[string]any{{"name": "build", "scope": "project", "entry": "directory", "paths": []string{"workspace/*"}, "directory_names": []string{"build"}}},
	}})
	_, result := scanQueryOptions(t, root, "--rules-file", path, "-q", "rule:project-build")
	assertScanPaths(t, result, []string{filepath.Dir(inside.path)})
	_, result = scanQueryOptions(t, root, "--rules-file", path, "-name", "build", "-q", "type:d !rule:project-build")
	assertScanPaths(t, result, []string{filepath.Dir(outside.path)})
}

func TestComposedRuleListingAndSourceDisappearance(t *testing.T) {
	var listing bytes.Buffer
	if err := Run([]string{"rule", "list"}, &listing); err != nil ||
		!strings.Contains(listing.String(), "rule:photo or rule:audio or rule:video") {
		t.Fatalf("listing must explain nested rules: %v %s", err, listing.String())
	}
	_, root, files := queryFixture(t)
	opts, result := scanQueryOptions(t, root, "-q", "rule:wework")
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	updated, _ := m.Update(result)
	m = updated.(model)
	if err := os.RemoveAll(filepath.Dir(files["wpdf"].path)); err != nil {
		t.Fatal(err)
	}
	refreshed := m.scanCommand()().(scanResult)
	if refreshed.targets == nil {
		t.Fatal("empty refresh must explicitly clear stale sources")
	}
	updated, _ = m.Update(refreshed)
	m = updated.(model)
	if len(m.opts.targets) != 0 || len(m.files) != 0 {
		t.Fatal("removed sources must not remain in the view or fall back")
	}
}

func TestRuleDepthLimitIncludesAlreadyValidatedDependencies(t *testing.T) {
	presets := []appPreset{{ID: "base", Name: "Base", Query: ".pdf"}}
	for index := 1; index <= 64; index++ {
		previous := "base"
		if index > 1 {
			previous = fmt.Sprintf("depth%d", index-1)
		}
		presets = append(presets, appPreset{ID: fmt.Sprintf("depth%d", index), Name: "Depth", Query: "rule:" + previous})
	}
	if _, err := newRuleCatalog(presets); err == nil {
		t.Fatal("prevalidated dependencies must not bypass nesting limits")
	}
}
