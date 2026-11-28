package app

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestVenvRuleSupportsMultipleTildeRootsAndRefresh(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	var want []string
	for _, root := range []string{"Downloads", "Program"} {
		writeFixture(t, home, root+"/app/pyproject.toml", "project")
		writeFixture(t, home, root+"/app/.venv/pyvenv.cfg", "cfg")
		writeFixture(t, home, root+"/app/.venv/lib/pkg.py", "123")
		want = append(want, filepath.Join(home, root, "app/.venv"))
	}
	writeFixture(t, home, "outside/.venv/pyvenv.cfg", "outside")
	opts, done, err := parseOptions([]string{"-q", "rule:venv", "~/Downloads/", "~/Program"}, io.Discard)
	if err != nil || done || len(opts.ruleRoots) != 2 {
		t.Fatalf("multiple project roots: %+v done=%v err=%v", opts, done, err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	assertScanPaths(t, result, want)
	if result.bytes != 12 {
		t.Fatalf("both roots must contribute their recursive size: %d", result.bytes)
	}
	next, _ := m.Update(result)
	m = next.(model)
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Downloads/app") || !strings.Contains(view, "Program/app") || !strings.Contains(opts.scanLocation(), "2 个扫描目录") {
		t.Fatalf("same-named projects across roots must be identifiable: %s", view)
	}
	writeFixture(t, home, "Program/another/.venv/pyvenv.cfg", "cfg")
	want = append(want, filepath.Join(home, "Program/another/.venv"))
	assertScanPaths(t, m.scanCommand()().(scanResult), want)
}

func TestMultipleOrdinaryRootsDeduplicateAliasesAndOverlaps(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	a := writeFixture(t, base, "one/a.txt", "123")
	b := writeFixture(t, base, "one/nested/b.txt", "12")
	c := writeFixture(t, base, "two/c.txt", "12345")
	writeFixture(t, base, "two/ignore.log", "ignored")
	one, two := filepath.Join(base, "one"), filepath.Join(base, "two")
	alias := filepath.Join(base, "one-alias")
	if err := os.Symlink(one, alias); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseOptions([]string{one, "-q", "match:*.txt", two, filepath.Join(one, "nested"), alias, one}, io.Discard)
	if err != nil || len(opts.targets) != 3 {
		t.Fatalf("duplicate physical roots must merge: %+v %v", opts, err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	assertScanPaths(t, result, []string{a.path, b.path, c.path})
	if result.bytes != 10 || !strings.Contains(opts.scanLocation(), "3 个扫描目录") {
		t.Fatalf("overlapping files must count once: %+v %s", result, opts.scanLocation())
	}
}

func TestMultipleFindRootsPreserveEachRootSpelling(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	a := writeFixture(t, base, "one/cache/a.txt", "123")
	b := writeFixture(t, base, "two/cache/b.txt", "12")
	t.Chdir(base)
	opts, _, err := parseOptions([]string{"one", "two", "-path", "*/cache/*"}, io.Discard)
	if err != nil || len(opts.targets) != 2 || opts.targets[0].findRoot != "one" || opts.targets[1].findRoot != "two" {
		t.Fatalf("find roots must preserve their relative input: %+v %v", opts, err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	assertScanPaths(t, m.scanCommand()().(scanResult), []string{a.path, b.path})
	// Same physical root, but only the second spelling matches this -path.
	opts, _, err = parseOptions([]string{base, ".", "-path", "./one/cache/*"}, io.Discard)
	if err != nil || len(opts.targets) != 2 {
		t.Fatalf("different find spellings must remain queryable: %+v %v", opts, err)
	}
	m = newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	assertScanPaths(t, m.scanCommand()().(scanResult), []string{a.path})
}

func TestFindAcrossSymlinkAndNestedRootsCountsEachFileOnce(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	file := writeFixture(t, base, "real/child/data.txt", "1234")
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(filepath.Join(base, "real"), alias); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseOptions([]string{alias, filepath.Join(base, "real/child"), "-L", "-name", "*.txt"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	if result.err != nil || len(result.files) != 1 || result.bytes != 4 || !sameFileInfo(result.files[0].info, file.info) {
		t.Fatalf("the same physical path must not appear through both roots: %+v", result)
	}
}

func TestProjectRulesApplyAllRootsWithoutRepeatingGlobalCaches(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, root := range []string{"Downloads", "Program"} {
		writeFixture(t, home, root+"/App/App.xcodeproj/project.pbxproj", "project")
		writeFixture(t, home, root+"/App/build/obj.o", "123")
	}
	writeFixture(t, home, "Library/Developer/Xcode/DerivedData/shared/data", "1234")
	opts, _, err := parseOptions([]string{"-q", "rule:xcode", "~/Downloads", "~/Program"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	global := 0
	for _, target := range opts.targets {
		if target.rule.Scope != "project" {
			global++
		}
	}
	if global != 1 {
		t.Fatalf("global rules should not repeat per project root: %d", global)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	if result.err != nil || len(result.files) != 3 || result.bytes != 10 {
		t.Fatalf("both project roots and one global cache must be scanned: %+v", result)
	}
}
