package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestFindDirectoryGitPatternListsWholeDirectories(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "project-a/.git/objects/data", "123")
	writeFixture(t, root, "project-b/.git/config", "12345")
	writeFixture(t, root, "ordinary.git", "regular file must be excluded")
	opts, _, err := parseOptions([]string{root, "-type", "d", "-path", "*.git"}, io.Discard)
	if err != nil || !opts.directories {
		t.Fatalf("directory query options: %+v %v", opts, err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	assertScanPaths(t, result, []string{filepath.Join(root, "project-a/.git"), filepath.Join(root, "project-b/.git")})
	if result.bytes != 8 {
		t.Fatalf("directory sizes must be recursive totals: %+v", result)
	}
	for _, entry := range result.files {
		if !entry.isDirectory() || entry.project != filepath.Dir(entry.path) {
			t.Fatal("directory find must preserve type and project context")
		}
	}
	next, _ := m.Update(result)
	view := ansi.Strip(next.(model).View())
	if !strings.Contains(view, "project-a") || !strings.Contains(view, "project-b") {
		t.Fatalf("same-named directory matches must identify their projects: %s", view)
	}
}

func TestFindDirectoryNameAndPathRetainNativeSemantics(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "log/a.txt", "12")
	writeFixture(t, root, "nested/log/b.txt", "123")
	for _, test := range []struct {
		expression []string
		count      int
	}{
		{[]string{"-type", "d", "-name", "log"}, 2},
		{[]string{"-type", "d", "-path", "*/log"}, 2},
		{[]string{"-type", "d", "-path", "log"}, 0},
	} {
		result := scanWithFind(context.Background(), root, findQuery{expression: test.expression}, fileFilter{})
		if result.err != nil || len(result.files) != test.count {
			t.Fatalf("expression %v: %+v", test.expression, result)
		}
	}
}

func TestFindMixedDirectoryResultsCollapseChildrenAcrossAliases(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "real/log/file.txt", "123")
	writeFixture(t, root, "real/outside.txt", "12345")
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(filepath.Join(root, "real"), alias); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseOptions([]string{alias, filepath.Join(root, "real/log"), "-L", "(", "-type", "d", "-name", "log", ")", "-o", "-type", "f"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	assertScanPaths(t, result, []string{filepath.Join(root, "real/log"), filepath.Join(root, "real/outside.txt")})
	if result.bytes != 8 {
		t.Fatal("whole directories must not double count their returned children")
	}
}

func TestShortTIsForwardedToFindRatherThanInclude(t *testing.T) {
	root := t.TempDir()
	args, query, err := splitFindArgs([]string{root, "-t", "d"})
	if err != nil || !reflect.DeepEqual(args, []string{"--", root}) || !reflect.DeepEqual(query.expression, []string{"-t", "d"}) {
		t.Fatalf("-t must stay in the native find expression: %v %+v %v", args, query, err)
	}
	opts, _, err := parseOptions([]string{root, "-t", "d"}, io.Discard)
	if err != nil || len(opts.filter.include) != 0 || !opts.find.active() {
		t.Fatalf("-t must not set extension filtering: %+v %v", opts, err)
	}
}

func TestNegatedDirectoryTypeDoesNotChangeFileQueryMode(t *testing.T) {
	root := t.TempDir()
	opts, _, err := parseOptions([]string{root, "!", "(", "-type", "d", ")", "-q", "match:*.txt"}, io.Discard)
	if err != nil || opts.directories {
		t.Fatalf("excluding directories must remain a file query: %+v %v", opts, err)
	}
}

func TestStartupDepthQueryMatchesNativeFind(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "First.app/Contents/binary", "123")
	writeFixture(t, root, "Second.app/Contents/binary", "12345")
	writeFixture(t, root, "plain.txt", "file")
	want := []string{filepath.Join(root, "First.app"), filepath.Join(root, "Second.app")}
	for _, args := range [][]string{
		{root, "-type", "d", "-mindepth", "1", "-maxdepth", "1"},
		{root, "-q", "type:d mindepth:1 maxdepth:1"},
		{root, "-q", "(type:d) (mindepth:1 maxdepth:1)"},
		{root, "-type", "d", "-mindepth", "1", "-q", "maxdepth:1"},
	} {
		_, result := scanQueryOptions(t, args...)
		assertScanPaths(t, result, want)
		if result.bytes != 8 {
			t.Fatalf("depth query must retain recursive sizes and native traversal: %+v", result)
		}
	}
	_, result := scanQueryOptions(t, root, "-q", "type:d maxdepth:0")
	assertScanPaths(t, result, []string{root})
	_, result = scanQueryOptions(t, root, "-q", "type:f maxdepth:1")
	assertScanPaths(t, result, []string{filepath.Join(root, "plain.txt")})
}

func TestStartupDepthQueryRejectsInvalidLimits(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for _, expression := range []string{
		"maxdepth:-1", "maxdepth:+1", "maxdepth:1.5", "maxdepth:1d", "maxdepth:2147483648", "maxdepth:",
		"mindepth:no",
	} {
		if _, _, err := parseOptions([]string{root, "-q", expression}, io.Discard); err == nil {
			t.Errorf("accepted invalid startup traversal %q", expression)
		}
	}
	if _, err := parseListSearch("maxdepth:1"); err == nil {
		t.Fatal("list filtering must explain that traversal limits require a new scan")
	}
	query, err := parseListSearch(`"maxdepth:1"`)
	if err != nil || !query.matches(fileEntry{path: "/literal/maxdepth:1"}) {
		t.Fatalf("quoted depth prefix must remain literal: %v", err)
	}
}
