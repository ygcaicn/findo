package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLiveQueryRefreshesChangedPathsAcrossRoots(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	left, right := filepath.Join(base, "left"), filepath.Join(base, "right")
	removed := writeFixture(t, left, "removed.txt", "old")
	changed := writeFixture(t, left, "changed.txt", "old")
	unaffected := writeFixture(t, right, "other.txt", "old")
	opts, initial := scanQueryOptions(t, left, right, "-q", ".txt size:+0c")
	if err := os.Remove(removed.path); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, left, "changed.txt", "updated contents")
	added := writeFixture(t, left, "added.txt", "new")
	writeFixture(t, left, "ignored.jpg", "new")
	// No event for right: its entry must be reused, not re-statted.
	writeFixture(t, right, "other.txt", "changed but not yet reported")
	changes := fileChanges{Paths: []string{removed.path, changed.path, added.path}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	if result.err != nil || !result.partial || !slices.Contains(result.refreshedPaths, changed.path) || slices.Contains(result.refreshedRoots, left) {
		t.Fatalf("refresh must target individual paths: %v, roots=%v, paths=%v", result.err, result.refreshedRoots, result.refreshedPaths)
	}
	files := mergeLiveResults(initial.files, result)
	assertScanPaths(t, scanResult{files: files}, []string{changed.path, added.path, unaffected.path})
	for _, file := range files {
		if file.path == changed.path && file.size != int64(len("updated contents")) {
			t.Fatal("changed metadata was not refreshed")
		}
		if file.path == unaffected.path && file.size != unaffected.size {
			t.Fatal("unaffected root was scanned")
		}
	}
}

func TestLiveQueryOverlappingRootsAndDirectorySize(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "app/.venv/pyvenv.cfg", "cfg")
	changed := writeFixture(t, root, "app/.venv/lib/data.bin", "x")
	opts, initial := scanQueryOptions(t, root, filepath.Join(root, "app"), "-q", "rule:venv or .bin")
	if initial.err != nil || len(initial.files) != 1 || initial.files[0].size != 4 {
		t.Fatalf("baseline: %+v", initial)
	}
	writeFixture(t, root, "app/.venv/lib/data.bin", "123456789")
	changes := fileChanges{Paths: []string{changed.path}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	files := mergeLiveResults(initial.files, result)
	if result.err != nil || len(result.refreshedRoots) != 0 || len(files) != 1 || files[0].size != 12 || files[0].covered != initial.files[0].covered {
		t.Fatalf("overlapping roots must update one cached directory: err=%v roots=%v files=%d", result.err, result.refreshedRoots, len(files))
	}
}

func TestLiveQueryDiscoversNewGlobSourceAndRemovesOldSource(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "rules.yaml")
	data := "version: 1\nrules:\n  watched:\n    sources:\n      - roots:\n          paths: [" + filepath.Join(base, "accounts/*/media") + "]\n        select:\n          files: '.txt'\n"
	if err := os.WriteFile(config, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseOptions([]string{"--rules-file", config, "-q", "rule:watched"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	initial := opts.plan.scan(context.Background())
	if initial.err != nil || len(initial.files) != 0 {
		t.Fatalf("missing source: %+v", initial)
	}
	added := writeFixture(t, base, "accounts/new/media/added.txt", "new")
	changes := fileChanges{Paths: []string{filepath.Join(base, "accounts/new")}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	assertScanPaths(t, result, []string{added.path})
	if err := os.RemoveAll(filepath.Join(base, "accounts/new")); err != nil {
		t.Fatal(err)
	}
	removed := opts.plan.scanChanged(context.Background(), &changes, result.targets)
	if removed.err != nil || len(mergeLiveResults(result.files, removed)) != 0 {
		t.Fatalf("removed source was retained: %+v", removed)
	}
}

func TestLiveQueryRootRemovalAndRecreation(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "watched")
	old := writeFixture(t, root, "old.txt", "x")
	opts, initial := scanQueryOptions(t, root)
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	changes := fileChanges{Paths: []string{old.path}}
	removed := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	if removed.err != nil || len(mergeLiveResults(initial.files, removed)) != 0 {
		t.Fatalf("root removal: %+v", removed)
	}
	newFile := writeFixture(t, root, "new.txt", "new")
	changes.Paths = []string{newFile.path}
	recreated := opts.plan.scanChanged(context.Background(), &changes, removed.targets)
	assertScanPaths(t, recreated, []string{newFile.path})
}

func TestLiveQueryRetainsNativeFindConstraints(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := writeFixture(t, root, "nested/old.txt", "old")
	opts, initial := scanQueryOptions(t, root, "-path", "*/nested/*", "-size", "+2c")
	newFile := writeFixture(t, root, "nested/new.txt", "new")
	writeFixture(t, root, "ignored.txt", "big enough")
	writeFixture(t, root, "nested/small.txt", "x")
	changes := fileChanges{Paths: []string{newFile.path}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	assertScanPaths(t, scanResult{files: mergeLiveResults(initial.files, result)}, []string{old.path, newFile.path})
}

func TestLiveQueryFollowingLinksUsesFullReplacement(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	external := writeFixture(t, outside, "external.txt", "old")
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	opts, initial := scanQueryOptions(t, root, "-L", "-name", "*.txt")
	assertScanPaths(t, initial, []string{external.path})
	if err := os.Remove(external.path); err != nil {
		t.Fatal(err)
	}
	added := writeFixture(t, root, "new.txt", "new")
	changes := fileChanges{Paths: []string{added.path}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	if result.partial {
		t.Fatal("following symlinks must replace the entire canonical result set")
	}
	assertScanPaths(t, scanResult{files: mergeLiveResults(initial.files, result)}, []string{added.path})
}
