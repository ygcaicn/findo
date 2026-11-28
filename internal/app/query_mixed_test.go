package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const mixedAppAndLibraryQuery = "(type:d ipath:*.app maxdepth:3) or (type:f iname:*.so)"

func mixedQueryFixture(t *testing.T) (string, []string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := filepath.Join(incrementalRoot(t), "[mixed roots]")
	writeFixture(t, root, "One.APP/Contents/inside.so", "123")
	writeFixture(t, root, "nested/level/Three.app/data", "12345")
	deep := writeFixture(t, root, "too/deep/level/Four.app/Contents/deep.so", "1234567")
	library := writeFixture(t, root, "modules/a/b/c/Library.SO", "123456789")
	writeFixture(t, root, "ordinary.app", "file, not a directory")
	writeFixture(t, root, "directory.so/ordinary.txt", "directory, not a file")
	return root, []string{filepath.Join(root, "One.APP"), filepath.Join(root, "nested/level/Three.app"), deep.path, library.path}
}

func TestMixedFileAndDirectoryBranchesKeepIndependentDepths(t *testing.T) {
	root, want := mixedQueryFixture(t)
	for _, native := range []bool{false, true} {
		args := []string{root + "/", "-q", mixedAppAndLibraryQuery}
		if native {
			args = append(args, "-name", "*")
		}
		_, result := scanQueryOptions(t, args...)
		assertScanPaths(t, result, want)
		if result.bytes != 24 {
			t.Fatalf("mixed results must count directory contents once: %d", result.bytes)
		}
	}
	_, apps := scanQueryOptions(t, root, "-type", "d", "-ipath", "*.app", "-maxdepth", "3")
	assertScanPaths(t, apps, want[:2])
	_, queryApps := scanQueryOptions(t, root, "-q", "type:d ipath:*.app maxdepth:3")
	assertScanPaths(t, queryApps, want[:2])
}

func TestMixedDepthBranchesMatchBothIndexModes(t *testing.T) {
	root, want := mixedQueryFixture(t)
	for _, mode := range []string{"--index", "--index-root"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "mixed.fo")
			opts, session := openTestIndex(t, root, mode, path, "-q", mixedAppAndLibraryQuery)
			assertScanPaths(t, opts.plan.scan(context.Background()), want)
			if err := session.Close(); err != nil {
				t.Fatal(err)
			}
			loaded, _ := openTestIndex(t, mode, path, "-q", mixedAppAndLibraryQuery)
			assertScanPaths(t, loaded.plan.scan(context.Background()), want)
		})
	}
}

func TestMixedDepthRefreshFindsDeepFilesWithoutAddingDeepDirectories(t *testing.T) {
	root, want := mixedQueryFixture(t)
	opts, initial := scanQueryOptions(t, root, "-q", mixedAppAndLibraryQuery)
	added := writeFixture(t, root, "new/very/deep/tree/Added.SO", "new library")
	deepApp := writeFixture(t, root, "new/very/deep/New.app/data", "not matched")
	changes := fileChanges{Paths: []string{added.path, filepath.Dir(deepApp.path)}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	assertScanPaths(t, result, append(want, added.path))
}

func TestDepthPredicatesKeepBooleanMeaning(t *testing.T) {
	root := incrementalRoot(t)
	shallow := writeFixture(t, root, "shallow.so", "1")
	middle := writeFixture(t, root, "one/two/middle.so", "12")
	deep := writeFixture(t, root, "one/two/three/deep.so", "123")
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"type:f (maxdepth:1 or mindepth:4)", []string{shallow.path, deep.path}},
		{"type:f !(maxdepth:1)", []string{middle.path, deep.path}},
		{"type:f !(mindepth:4)", []string{shallow.path, middle.path}},
		{"type:f !mindepth:0", nil},
		{"type:f (maxdepth:1 or maxdepth:3)", []string{shallow.path, middle.path}},
		{"type:f mindepth:3 maxdepth:3", []string{middle.path}},
		{"type:f maxdepth:2147483647", []string{shallow.path, middle.path, deep.path}},
	} {
		t.Run(test.query, func(t *testing.T) {
			_, result := scanQueryOptions(t, root, "-q", test.query)
			assertScanPaths(t, result, test.want)
		})
	}
}

func TestQueryDepthCountsFollowedLinksFromTheTraversalRoot(t *testing.T) {
	root := incrementalRoot(t)
	outside := incrementalRoot(t)
	library := writeFixture(t, outside, "folder/Library.SO", "data")
	if err := os.Symlink(outside, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	_, shallow := scanQueryOptions(t, root, "-L", "-q", "type:f iname:*.so maxdepth:2")
	assertScanPaths(t, shallow, nil)
	_, deep := scanQueryOptions(t, root, "-L", "-q", "type:f iname:*.so maxdepth:3")
	assertScanPaths(t, deep, []string{library.path})
}

func TestNameAndPathPredicatesUseTheirOwnScopeAndCase(t *testing.T) {
	file := fileEntry{path: "/some.app/Plugin.SO", name: "Plugin.SO"}
	for _, test := range []struct {
		query string
		want  bool
	}{
		{"iname:*.so", true}, {"name:*.so", false}, {"name:*.SO", true},
		{"ipath:*/PLUGIN.so", true}, {"path:*/Plugin.SO", true}, {"path:*/plugin.so", false},
		{"iname:*.app", false}, {"ipath:*.app/*", true}, {"iname:*/Plugin.SO", false},
	} {
		query, err := parseListSearch(test.query)
		if err != nil || query.matches(file) != test.want {
			t.Errorf("%s: expected %v, err=%v", test.query, test.want, err)
		}
	}
}
