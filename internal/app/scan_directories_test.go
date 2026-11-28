package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestNodeModulesListsWholeDirectoriesWithProjectContext(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "team-a/app/package.json", "{}")
	writeFixture(t, root, "team-b/app/package.json", "{}")
	writeFixture(t, root, "team-a/app/node_modules/lib/code.js", "123")
	writeFixture(t, root, "team-a/app/node_modules/lib/node_modules/nested/code.js", "12")
	writeFixture(t, root, "team-b/app/node_modules/lib/code.js", "12345")
	writeFixture(t, root, "team-a/app/src/keep.js", "source")
	outside := writeFixture(t, t.TempDir(), "outside.js", "must not be counted or moved")
	if err := os.Symlink(outside.path, filepath.Join(root, "team-a/app/node_modules/external.js")); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseOptions([]string{root, "-q", "rule:nodemoudules"}, io.Discard)
	if err != nil || len(opts.apps) != 1 || opts.apps[0] != "node_modules" {
		t.Fatalf("project preset options: %+v %v", opts, err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	assertScanPaths(t, result, []string{filepath.Join(root, "team-a/app/node_modules"), filepath.Join(root, "team-b/app/node_modules")})
	if result.bytes != 10 {
		t.Fatalf("directory sizes must include nested files once and skip symlink targets: %d", result.bytes)
	}
	for _, entry := range result.files {
		if !entry.isDirectory() || !strings.Contains(entry.presentation.secondary, "node_modules") || entry.project != filepath.Dir(entry.path) {
			t.Fatalf("missing project context: %+v", entry)
		}
	}
	next, _ := m.Update(result)
	m = next.(model)
	for _, width := range []int{48, 84, 110} {
		m.width = width
		view := ansi.Strip(m.View())
		if !strings.Contains(view, "team-a/app") || !strings.Contains(view, "team-b/app") || !strings.Contains(view, "名称 / 项目") {
			t.Fatalf("same-named directories must remain distinguishable at width %d: %s", width, view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("directory row overflows width %d: %q", width, line)
			}
		}
	}
	m.query = "team-b"
	m.rebuildVisible("")
	if len(m.visible) != 1 || !strings.Contains(m.focusedPath(), "team-b") {
		t.Fatal("list search must match the project, not only node_modules")
	}
}

func TestProjectBuildRulesRequireTheirOwnMarkers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	for _, marker := range []string{"ios/App.xcodeproj/project.pbxproj", "swift/Package.swift", "rust/Cargo.toml", "android/settings.gradle", "android/app/build.gradle", "python/pyproject.toml", "web/package.json"} {
		writeFixture(t, root, marker, "project")
	}
	var want []string
	for _, fixture := range []struct{ directory, file, data string }{
		{"ios/build", "obj.o", "12345"}, {"swift/.build", "debug.o", "123"},
		{"rust/target", "debug/bin", "1234567"}, {"android/.gradle", "cache", "12"},
		{"android/app/build", "obj.o", "1234"}, {"python/src/__pycache__", "code.pyc", "12"},
		{"python/.pytest_cache", "cache", "1"}, {"web/.next", "cache", "12"}, {"web/.turbo", "cache", "1"},
	} {
		writeFixture(t, root, filepath.Join(fixture.directory, fixture.file), fixture.data)
		want = append(want, filepath.Join(root, fixture.directory))
	}
	writeFixture(t, root, "unrelated/build/keep.txt", "ordinary source")
	writeFixture(t, root, "unrelated/target/keep.txt", "ordinary source")
	writeFixture(t, root, "unrelated/.build/keep.txt", "ordinary source")
	opts, _, err := parseOptions([]string{root, "-q", "rule:xcode or rule:swift or rule:rust or rule:python or rule:gradle or rule:node-build"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	result := opts.plan.scan(context.Background())
	assertScanPaths(t, result, want)
	if result.bytes != 27 {
		t.Fatalf("wrong aggregate size: %d", result.bytes)
	}
	for _, entry := range result.files {
		if entry.project == "" || entry.category == "" || entry.label == "" {
			t.Fatalf("missing project/rule identification: %+v", entry)
		}
	}
}

func TestXcodeDerivedDataReadsProjectMetadata(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Xcode plist metadata uses the macOS plutil tool")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	base := filepath.Join(home, "Library/Developer/Xcode/DerivedData")
	for _, team := range []string{"team-a", "team-b"} {
		workspace := filepath.Join(home, "Projects", team, "ios", "App.xcworkspace")
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>WorkspacePath</key><string>%s</string></dict></plist>`, html.EscapeString(workspace))
		info := writeFixture(t, base, team+"-hash/info.plist", plist)
		writeFixture(t, base, team+"-hash/Build/output.o", "data")
		if output, err := exec.Command("/usr/bin/plutil", "-convert", "binary1", info.path).CombinedOutput(); err != nil {
			t.Fatalf("create binary plist fixture: %v %s", err, output)
		}
	}
	writeFixture(t, base, "ModuleCache.noindex/data", "shared")
	opts, _, err := parseOptions([]string{t.TempDir(), "-q", "rule:xcode"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	result := opts.plan.scan(context.Background())
	if result.err != nil || len(result.files) != 3 {
		t.Fatalf("DerivedData scan failed: %+v", result)
	}
	for _, entry := range result.files {
		if entry.name == "ModuleCache.noindex" {
			if entry.project != "" || !strings.Contains(entry.label, "Xcode") {
				t.Fatalf("shared caches must not be attributed to a project: %+v", entry)
			}
			continue
		}
		team := strings.TrimSuffix(entry.name, "-hash")
		if !strings.Contains(entry.label, "~/Projects/"+team+"/ios [App]") || entry.project != filepath.Join(home, "Projects", team, "ios") {
			t.Fatalf("DerivedData must show the original workspace: %+v", entry)
		}
	}
}

func TestDirectoryQueriesAcceptFindAndEmptyProjects(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	for _, flags := range [][]string{{"-type", "f"}, {"-mtime", "+30"}} {
		opts, _, err := parseOptions(append([]string{root, "-q", "rule:node_modules"}, flags...), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		assertScanPaths(t, opts.plan.scan(context.Background()), nil)
	}
	opts, _, err := parseOptions([]string{root, "-q", "rule:node_modules"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	assertScanPaths(t, opts.plan.scan(context.Background()), nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := opts.plan.scan(ctx); !errors.Is(result.err, context.Canceled) {
		t.Fatal("directory scans must support cancellation")
	}
}

func TestDirectoryResultsCollapseCoveredEntries(t *testing.T) {
	root := t.TempDir()
	file := writeFixture(t, root, "node_modules/pkg/code.js", "123")
	info, err := os.Stat(filepath.Join(root, "node_modules"))
	if err != nil {
		t.Fatal(err)
	}
	directory := fileEntry{path: filepath.Join(root, "node_modules"), info: info, size: 3}
	result := collapseDirectoryEntries(scanResult{files: []fileEntry{file, directory}, bytes: 6})
	if len(result.files) != 1 || result.files[0].path != directory.path || result.bytes != 3 {
		t.Fatalf("a directory and its children must not count twice: %+v", result)
	}
}

func TestProjectDirectoryPathsWithGlobCharacters(t *testing.T) {
	root := filepath.Join(t.TempDir(), "projects [test]")
	writeFixture(t, root, "app/package.json", "{}")
	writeFixture(t, root, "app/node_modules/cache.js", "123")
	t.Setenv("HOME", t.TempDir())
	opts, _, err := parseOptions([]string{root, "-q", "rule:node_modules"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	result := scanTargets(context.Background(), opts.targets, findQuery{}, fileFilter{})
	if result.err != nil || len(result.files) != 1 || result.files[0].size != 3 || !strings.HasSuffix(result.files[0].project, "/app") {
		t.Fatalf("literal project-root characters must not become glob syntax: %+v", result)
	}
}

func TestProjectLabelsKeepUniqueNamesVisibleInDeepTrees(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	for _, team := range []string{"team-alpha", "team-beta"} {
		project := filepath.Join("very-long-common-workspace-prefix", team, "src", "app")
		writeFixture(t, root, filepath.Join(project, "package.json"), "{}")
		writeFixture(t, root, filepath.Join(project, "node_modules", "cache"), "1")
	}
	opts, _, err := parseOptions([]string{root, "-q", "rule:node_modules"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	next, _ := m.Update(m.scanCommand()())
	m = next.(model)
	m.width = 48
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "team-alpha/src/app") || !strings.Contains(view, "team-beta/src/app") {
		t.Fatalf("deep common prefixes must not hide the project identity: %s", view)
	}
}

func TestDirectoryRootRemovedAfterScanIsAnEmptyResult(t *testing.T) {
	root := t.TempDir()
	file := writeFixture(t, root, "cache/data", "1")
	target := scanTarget{root: filepath.Dir(file.path), rule: appRule{Entry: "directory", Name: "cache"}}
	if err := os.Rename(target.root, filepath.Join(root, "moved-cache")); err != nil {
		t.Fatal(err)
	}
	result := scanTargets(context.Background(), []scanTarget{target}, findQuery{}, fileFilter{})
	if result.err != nil || len(result.files) != 0 {
		t.Fatalf("a cleaned cache root must not make refresh fail: %+v", result)
	}
}

func TestMissingGlobalDirectoryCacheDoesNotFallBackAndRefreshDiscoversIt(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	opts, _, err := parseOptions([]string{"-q", "rule:package-cache"}, io.Discard)
	if err != nil || len(opts.targets) != 0 {
		t.Fatalf("an absent global cache should be an empty scope: %+v %v", opts, err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	if result.err != nil || len(result.files) != 0 {
		t.Fatal("no matching cache must never fall back to scanning the working directory")
	}
	writeFixture(t, home, ".npm/_cacache/data", "1234")
	result = m.scanCommand()().(scanResult)
	if result.err != nil || len(result.files) != 1 || result.bytes != 4 {
		t.Fatalf("refresh must discover newly created cache roots: %+v", result)
	}
	next, _ := m.Update(result)
	if len(next.(model).opts.targets) != 1 {
		t.Fatal("refresh must update the displayed scope")
	}
}

func TestProjectRulesExcludePnpmStoreAtEveryScanRoot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "project/package.json", "{}")
	writeFixture(t, root, "project/node_modules/cache.js", "1")
	hash := "ddf858b6be85c3058dcfc583f7e02a9ca04df3f3e14c40cf1bc951e5c0d70bde"
	store := filepath.Join(root, "xx/.pnpm-store")
	packageRoot := filepath.Join(store, "v11/links/@/semver/6.3.1", hash)
	writeFixture(t, packageRoot, "node_modules/semver/index.js", "store data")
	writeFixture(t, root, "xx/pnpm-store/v11/node_modules/cache.js", "store data")
	for _, start := range []string{root, filepath.Join(root, "xx"), store, packageRoot, filepath.Join(packageRoot, "node_modules")} {
		opts, _, err := parseOptions([]string{start, "-q", "rule:node_modules or rule:python or rule:venv"}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		result := opts.plan.scan(context.Background())
		if result.err != nil {
			t.Fatal(result.err)
		}
		for _, entry := range result.files {
			if strings.Contains(entry.path, "pnpm-store") {
				t.Fatalf("store internals must be excluded even with a nested start: %s -> %s", start, entry.path)
			}
		}
		if start == root && (len(result.files) != 1 || result.files[0].path != filepath.Join(root, "project/node_modules")) {
			t.Fatal("store exclusion must preserve the project's own node_modules")
		}
	}
}

func TestVenvRulesRequireRealConfigurationFiles(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "project/pyproject.toml", "project")
	var want []string
	for _, name := range []string{".venv", "venv", "env", ".env", "venv-test"} {
		writeFixture(t, root, "project/"+name+"/pyvenv.cfg", "home = /usr/bin")
		writeFixture(t, root, "project/"+name+"/lib/pkg/__pycache__/cache.pyc", "cache")
		want = append(want, filepath.Join(root, "project", name))
	}
	writeFixture(t, root, "ordinary/env/source.py", "keep")
	if err := os.MkdirAll(filepath.Join(root, "ordinary/.env/pyvenv.cfg"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseOptions([]string{root, "-q", "rule:venv or rule:python"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	result := opts.plan.scan(context.Background())
	assertScanPaths(t, result, want)
	for _, entry := range result.files {
		if !entry.isDirectory() || entry.project != filepath.Join(root, "project") {
			t.Fatal("venvs must remain whole-directory entries with their project context")
		}
	}
}
