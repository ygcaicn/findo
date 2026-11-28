package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func incrementalRoot(t testing.TB) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestSingleFileEventDoesNotScanSiblingsInSameRoot(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(fmt.Sprint("native=", native), func(t *testing.T) {
			root := incrementalRoot(t)
			changed := writeFixture(t, root, "changed.txt", "x")
			sibling := writeFixture(t, root, "sibling.txt", "x")
			private := writeFixture(t, root, "private/keep.txt", "x")
			args := []string{root, "-q", ".txt"}
			if native {
				args = append(args, "-name", "*.txt")
			}
			opts, initial := scanQueryOptions(t, args...)
			writeFixture(t, root, "changed.txt", "updated")
			// These changes have no event in this batch. A root or parent rescan
			// would discover them and fail the assertions below.
			writeFixture(t, root, "sibling.txt", "unreported contents")
			writeFixture(t, root, "unreported.txt", "new")
			blocked := filepath.Dir(private.path)
			if err := os.Chmod(blocked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(blocked, 0o700) })
			changes := fileChanges{Paths: []string{changed.path}}
			result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
			if result.err != nil || result.skipped != 0 || len(result.refreshedRoots) != 0 || !slices.Equal(result.refreshedPaths, []string{changed.path}) {
				t.Fatalf("unexpected work: err=%v skipped=%d trees=%v paths=%v", result.err, result.skipped, result.refreshedRoots, result.refreshedPaths)
			}
			assertScanPaths(t, result, []string{changed.path, sibling.path, private.path})
			for _, file := range result.files {
				if file.path == changed.path && file.size != 7 || file.path == sibling.path && file.size != 1 {
					t.Fatalf("wrong incremental metadata for %s: %d", file.path, file.size)
				}
			}
		})
	}
}

func TestDirectoryAggregateUpdatesWithoutReadingSiblingSubtree(t *testing.T) {
	root := incrementalRoot(t)
	changed := writeFixture(t, root, "changed.bin", "x")
	private := writeFixture(t, root, "private/keep.bin", "xx")
	opts, initial := scanQueryOptions(t, root, "-q", "type:d")
	if initial.err != nil || len(initial.files) != 1 || initial.files[0].size != 3 {
		t.Fatal("invalid aggregate baseline")
	}
	blocked := filepath.Dir(private.path)
	if err := os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o700) })
	writeFixture(t, root, "changed.bin", "123456789")
	changes := fileChanges{Paths: []string{changed.path}, Flags: map[string]uint32{changed.path: 0x11000}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	if result.err != nil || result.skipped != 0 || len(result.refreshedRoots) != 0 || len(result.files) != 1 || result.files[0].size != 11 {
		t.Fatalf("aggregate must reuse sibling metadata: err=%v skipped=%d trees=%v files=%d", result.err, result.skipped, result.refreshedRoots, len(result.files))
	}
}

func TestDirectoryThresholdRevealsCachedDescendants(t *testing.T) {
	root := incrementalRoot(t)
	changed := writeFixture(t, root, "changed.txt", string(make([]byte, 100)))
	sibling := writeFixture(t, root, "sibling.txt", "x")
	opts, initial := scanQueryOptions(t, root, "-q", "(type:d size:+50c) or .txt")
	if initial.err != nil || len(initial.files) != 1 || initial.files[0].path != root {
		t.Fatal("root should cover the initial file matches")
	}
	writeFixture(t, root, "changed.txt", "x")
	writeFixture(t, root, "sibling.txt", "unreported contents")
	changes := fileChanges{Paths: []string{changed.path}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	result = initialFilterResult(t, opts, result)
	assertScanPaths(t, result, []string{changed.path, sibling.path})
	for _, file := range result.files {
		if file.size != 1 {
			t.Fatal("revealing a cached descendant must not re-stat its metadata")
		}
	}
}

func TestNewDirectoryScansOnlyNewSubtree(t *testing.T) {
	root := incrementalRoot(t)
	old := writeFixture(t, root, "old/keep.txt", "x")
	opts, initial := scanQueryOptions(t, root, "-q", ".txt")
	added := writeFixture(t, root, "new/nested/added.txt", "new")
	writeFixture(t, root, "old/unreported.txt", "new")
	newDirectory := filepath.Join(root, "new")
	changes := fileChanges{Paths: []string{newDirectory}, Flags: map[string]uint32{newDirectory: watchIsDir | watchCreated}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	assertScanPaths(t, result, []string{old.path, added.path})
	if !slices.Equal(result.refreshedRoots, []string{newDirectory}) {
		t.Fatalf("unexpected subtree traversal: %v", result.refreshedRoots)
	}
}

func TestMarkerChangeOnlyReclassifiesItsProject(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "first/.venv/lib/data.txt", "data")
	other := writeFixture(t, root, "other/keep.txt", "x")
	opts, initial := scanQueryOptions(t, root, "-q", "rule:venv or .txt")
	writeFixture(t, root, "other/unreported.txt", "new")
	marker := writeFixture(t, root, "first/.venv/pyvenv.cfg", "cfg")
	changes := fileChanges{Paths: []string{marker.path}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	assertScanPaths(t, result, []string{filepath.Dir(marker.path), other.path})
	if !slices.Equal(result.refreshedRoots, []string{filepath.Dir(marker.path)}) {
		t.Fatalf("marker change escaped its project: %v", result.refreshedRoots)
	}
}

func TestIncrementalNativePruneAndDepthKeepOriginalSemantics(t *testing.T) {
	root := incrementalRoot(t)
	keep := writeFixture(t, root, "keep.txt", "x")
	skipped := writeFixture(t, root, "skip/hidden.txt", "x")
	deep := writeFixture(t, root, "nested/deep.txt", "x")
	for _, args := range [][]string{
		{root, "-path", "*/skip", "-prune", "-o", "-type", "f"},
		{root, "-maxdepth", "1", "-type", "f"},
	} {
		opts, initial := scanQueryOptions(t, args...)
		changes := fileChanges{Paths: []string{skipped.path, deep.path}}
		result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
		if slices.Contains(args, "-prune") {
			assertScanPaths(t, result, []string{keep.path, deep.path})
		} else {
			assertScanPaths(t, result, []string{keep.path})
		}
	}
}

func TestIncrementalNativeRelativeRootAndLiteralGlobCharacters(t *testing.T) {
	root, err := os.MkdirTemp(".", ".findo-incremental-[literal]-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, err = filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	changed := writeFixture(t, root, "nested/file[1].txt", "x")
	other := writeFixture(t, root, "other.txt", "x")
	spelling := "./" + filepath.Base(root) + "/"
	opts, initial := scanQueryOptions(t, spelling, "-path", escapeFindGlob(spelling)+"nested/*", "-size", "+0c")
	assertScanPaths(t, initial, []string{changed.path})
	writeFixture(t, root, "nested/file[1].txt", "updated")
	changes := fileChanges{Paths: []string{changed.path, other.path}}
	result := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	assertScanPaths(t, result, []string{changed.path})
	if result.files[0].size != 7 {
		t.Fatal("relative find spelling or literal glob characters broke the update")
	}
}

func TestIncrementalDirectoryRenameAndDeletion(t *testing.T) {
	root := incrementalRoot(t)
	old := writeFixture(t, root, "old/nested/data.bin", "123")
	writeFixture(t, root, "keep.bin", "xx")
	opts, initial := scanQueryOptions(t, root, "-q", "type:d")
	oldDirectory, newDirectory := filepath.Join(root, "old"), filepath.Join(root, "new")
	if err := os.Rename(oldDirectory, newDirectory); err != nil {
		t.Fatal(err)
	}
	changes := fileChanges{Paths: []string{oldDirectory, newDirectory}, Flags: map[string]uint32{
		oldDirectory: watchIsDir | watchRenamed, newDirectory: watchIsDir | watchRenamed,
	}}
	renamed := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	if renamed.err != nil || len(renamed.files) != 1 || renamed.files[0].size != 5 {
		t.Fatal("rename corrupted the aggregate")
	}
	newFile := filepath.Join(newDirectory, "nested", filepath.Base(old.path))
	if err := os.Remove(newFile); err != nil {
		t.Fatal(err)
	}
	changes = fileChanges{Paths: []string{newFile}, Flags: map[string]uint32{newFile: watchRemoved}}
	deleted := opts.plan.scanChanged(context.Background(), &changes, renamed.targets)
	if deleted.err != nil || len(deleted.files) != 1 || deleted.files[0].size != 2 {
		t.Fatal("file deletion did not subtract cached size")
	}
}

func BenchmarkRefreshSingleFile(b *testing.B) {
	root := incrementalRoot(b)
	for index := 0; index < 5000; index++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%04d.txt", index)), []byte("data"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	for _, incremental := range []bool{false, true} {
		b.Run(fmt.Sprint("incremental=", incremental), func(b *testing.B) {
			opts, _, err := parseOptions([]string{root, "-q", ".txt"}, io.Discard)
			if err != nil {
				b.Fatal(err)
			}
			baseline := opts.plan.scan(context.Background())
			changes := fileChanges{Paths: []string{filepath.Join(root, "file-0000.txt")}}
			b.ReportAllocs()
			b.ResetTimer()
			for index := 0; index < b.N; index++ {
				var result scanResult
				if incremental {
					result = opts.plan.scanChanged(context.Background(), &changes, baseline.targets)
				} else {
					result = opts.plan.scan(context.Background())
				}
				if result.err != nil || len(result.files) != 5000 {
					b.Fatal("invalid refresh")
				}
			}
		})
	}
}
