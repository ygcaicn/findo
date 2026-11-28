package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueryIndexStoresAllMatchesWithoutRootInventory(t *testing.T) {
	root := incrementalRoot(t)
	var paths []string
	for i := 0; i < indexPreviewRows+23; i++ {
		paths = append(paths, writeFixture(t, root, fmt.Sprintf("docs/%03d.txt", i), "document").path)
	}
	writeFixture(t, root, "hidden/data.bin", "not matched")
	path := filepath.Join(t.TempDir(), "docs.fo")
	opts, session := openTestIndex(t, root, "--index", path, "-q", ".txt")
	assertScanPaths(t, opts.plan.scan(context.Background()), paths)
	if len(session.trees) != 0 {
		t.Fatal("query indexing built a complete root inventory")
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	var saved []string
	meta, err := loadQueryIndex(context.Background(), path, func(file fileEntry) {
		saved = append(saved, file.path)
		if _, err := validateForMove(file); err != nil {
			t.Errorf("query cache lost file identity: %v", err)
		}
	})
	if err != nil || meta.kind() != indexQuery || !meta.Complete || meta.Entries != uint64(len(paths)) || len(saved) != len(paths) {
		t.Fatalf("query index does not contain all matches: %+v, %d rows, %v", meta, len(saved), err)
	}
	if _, _, err := loadIndex(context.Background(), path); err == nil {
		t.Fatal("query results can be mistaken for complete root coverage")
	}
	newFile := writeFixture(t, root, "new.txt", "new document")
	loaded, reused := openTestIndex(t, path, "-q", ".txt")
	assertScanPaths(t, loaded.plan.scan(context.Background()), paths)
	paths = append(paths, newFile.path)
	assertScanPaths(t, loaded.plan.scanChanged(context.Background(), &fileChanges{Paths: []string{newFile.path}}, loaded.targets), paths)
	if len(reused.trees) != 0 {
		t.Fatal("refresh built a root inventory")
	}
}

func TestQueryIndexChangedQueryAndNativeConditionsRescan(t *testing.T) {
	root := incrementalRoot(t)
	text := writeFixture(t, root, "doc.txt", "document")
	binary := writeFixture(t, root, "data.bin", "binary")
	path := filepath.Join(t.TempDir(), "query.fo")
	opts, first := openTestIndex(t, root, "--index", path, "-q", ".txt")
	assertScanPaths(t, opts.plan.scan(context.Background()), []string{text.path})
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	changed, second := openTestIndex(t, "--index", path, "-q", ".bin")
	assertScanPaths(t, changed.plan.scan(context.Background()), []string{binary.path})
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	native, third := openTestIndex(t, root, "--index", path, "-name", "*.txt")
	assertScanPaths(t, native.plan.scan(context.Background()), []string{text.path})
	if err := third.Close(); err != nil {
		t.Fatal(err)
	}
	filtered, _ := openTestIndex(t, root, "--index", path, "-name", "*.bin")
	assertScanPaths(t, filtered.plan.scan(context.Background()), []string{binary.path})
}

func TestQueryIndexFingerprintAndRootMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := incrementalRoot(t)
	writeFixture(t, root, "one.txt", "text")
	query := indexTestOptions(t, root, "--index", "-q", ".txt")
	same := indexTestOptions(t, "--index", root, "-q", ".txt")
	other := indexTestOptions(t, root, "--index", "-q", ".bin")
	native := indexTestOptions(t, root, "--index", "-q", ".txt", "-name", "one*")
	collection := indexTestOptions(t, root, "--index", "-q", ".txt", "-c", filepath.Join(root, "collect"))
	if query.indexRequests[0].path != same.indexRequests[0].path {
		t.Fatal("argument order changed the query cache path")
	}
	for _, changed := range []options{other, native, collection} {
		if query.indexRequests[0].path == changed.indexRequests[0].path {
			t.Fatal("query inputs did not change the query cache path")
		}
	}
	full := indexTestOptions(t, root, "--index-root", "-q", ".txt")
	otherRootQuery := indexTestOptions(t, root, "--index-root", "-q", ".bin")
	if full.indexRequests[0].path != otherRootQuery.indexRequests[0].path || full.indexKind != indexRoot || query.indexRequests[0].path == full.indexRequests[0].path {
		t.Fatal("root and query modes were conflated")
	}
	plain := indexTestOptions(t, root, "-q", ".txt")
	if len(plain.indexRequests) != 0 {
		t.Fatal("ordinary queries create a persistent index")
	}
	if _, _, err := parseOptions([]string{root, "--index", "--index-root"}, io.Discard); err == nil {
		t.Fatal("conflicting index modes were accepted")
	}
	if _, _, err := parseOptions([]string{root, "--index_root"}, io.Discard); err == nil {
		t.Fatal("nonstandard --index_root alias was accepted")
	}
	var explanation bytes.Buffer
	if err := Run([]string{root, "--index", "-q", ".txt", "--explain"}, &explanation); err != nil || !strings.Contains(explanation.String(), "mode: query") {
		t.Fatalf("query mode not explained: %s, %v", explanation.String(), err)
	}
}

func TestQueryIndexRuleChangesInvalidateResults(t *testing.T) {
	root := incrementalRoot(t)
	text := writeFixture(t, root, "doc.txt", "document")
	binary := writeFixture(t, root, "data.bin", "binary")
	config := configFixture(t, t.TempDir(), "rules.yaml", "version: 1\nrules:\n  selected:\n    query: '.txt'\n")
	path := filepath.Join(t.TempDir(), "query.fo")
	opts, first := openTestIndex(t, root, "--index", path, "--rules-file", config, "-q", "rule:selected")
	assertScanPaths(t, opts.plan.scan(context.Background()), []string{text.path})
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("version: 1\nrules:\n  selected:\n    query: '.bin'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, _ := openTestIndex(t, root, "--index", path, "--rules-file", config, "-q", "rule:selected")
	assertScanPaths(t, changed.plan.scan(context.Background()), []string{binary.path})
}

func TestQueryIndexEmptyResultsRefreshAndCancelledWrite(t *testing.T) {
	root := incrementalRoot(t)
	path := filepath.Join(root, "query.fo")
	opts, first := openTestIndex(t, root, "--index", path, "-q", ".txt")
	assertScanPaths(t, opts.plan.scan(context.Background()), nil)
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, session := openTestIndex(t, "--index", path, "-q", ".txt", "--auto-refresh")
	file := writeFixture(t, root, "new.txt", "new")
	assertScanPaths(t, loaded.plan.scan(context.Background()), []string{file.path})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := loaded.plan.scan(ctx); result.err == nil {
		t.Fatal("cancelled query scan succeeded")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("cancelled scan replaced a valid query index")
	}
	if len(session.trees) > 0 || !session.ignores(path+".lock") {
		t.Fatal("query indexing retained a root tree or exposed its lock")
	}
}

func TestQueryIndexPagedRoundTrip(t *testing.T) {
	root := incrementalRoot(t)
	for i := 0; i < 150; i++ {
		writeFixture(t, root, fmt.Sprintf("%03d.txt", i), "match")
	}
	writeFixture(t, root, "hidden.bin", "hidden")
	path := filepath.Join(t.TempDir(), "paged.fo")
	opts, first := openTestIndex(t, root, "--index", path, "-q", ".txt")
	opts.paged = true
	m := newModel(opts)
	defer m.cancelScan()
	defer m.preview.Close()
	result := m.scanPaged(nil)
	if result.err != nil {
		t.Fatal(result.err)
	}
	defer result.store.Close()
	count, _, _ := result.store.statistics()
	if count != 150 || len(first.trees) != 0 {
		t.Fatalf("wrong paged index: %d rows, %d roots", count, len(first.trees))
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, second := openTestIndex(t, "--index", path, "-q", ".txt")
	loaded.paged = true
	reopened := newModel(loaded)
	defer reopened.cancelScan()
	defer reopened.preview.Close()
	restored := reopened.scanPaged(nil)
	if restored.err != nil {
		t.Fatal(restored.err)
	}
	defer restored.store.Close()
	count, _, _ = restored.store.statistics()
	if count != 150 || !second.loaded || len(second.trees) != 0 {
		t.Fatalf("paged cache was not reused in full: %d rows, loaded=%v", count, second.loaded)
	}
}

func TestQueryIndexMergePreservesEachFilesCoverage(t *testing.T) {
	left, right := incrementalRoot(t), incrementalRoot(t)
	leftFile := writeFixture(t, left, "one.txt", "left")
	rightFile := writeFixture(t, right, "two.txt", "right")
	var paths []string
	for _, root := range []string{left, right} {
		path := filepath.Join(t.TempDir(), "query.fo")
		opts, session := openTestIndex(t, root, "--index", path, "-q", ".txt")
		if result := opts.plan.scan(context.Background()); result.err != nil {
			t.Fatal(result.err)
		}
		if err := session.Close(); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	merged, session := openTestIndex(t, paths[0], paths[1], "-q", ".txt")
	want := []string{leftFile.path, rightFile.path}
	assertScanPaths(t, merged.plan.scan(context.Background()), want)
	if !session.loaded {
		t.Fatal("combined query caches were not reused")
	}
	assertScanPaths(t, merged.plan.scanChanged(context.Background(), &fileChanges{Rescan: true}, merged.targets), want)
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	for i, root := range []string{left, right} {
		meta, err := indexHeader(paths[i])
		if err != nil || len(meta.Roots) != 1 || meta.Roots[0].Path != root || meta.Entries != 1 {
			t.Fatalf("merging expanded individual cache coverage: %+v, %v", meta, err)
		}
		writeFixture(t, root, "later.txt", "not in snapshot")
		loaded, reused := openTestIndex(t, "--index", paths[i], "-q", ".txt")
		assertScanPaths(t, loaded.plan.scan(context.Background()), []string{want[i]})
		if !reused.loaded {
			t.Fatal("merging invalidated the original cache key")
		}
	}
}

func TestQueryIndexIgnoresOwnFilesAndRejectsCorruption(t *testing.T) {
	root := incrementalRoot(t)
	file := writeFixture(t, root, "keep.txt", "keep")
	path := filepath.Join(root, "query.fo")
	opts, session := openTestIndex(t, root, "--index", path)
	assertScanPaths(t, opts.plan.scan(context.Background()), []string{file.path})
	assertScanPaths(t, opts.plan.scanChanged(context.Background(), &fileChanges{Rescan: true}, opts.targets), []string{file.path})
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 0x80
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadQueryIndex(context.Background(), path, func(fileEntry) {}); err == nil {
		t.Fatal("corrupt query body was accepted")
	}
}

func TestIndexModesRejectWrongFileTypeAndLoadLegacyRoots(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "one.txt", "text")
	for _, flag := range []string{"--index", "--index-root"} {
		path := filepath.Join(t.TempDir(), "index.fo")
		opts, session := openTestIndex(t, root, flag, path)
		if result := opts.plan.scan(context.Background()); result.err != nil {
			t.Fatal(result.err)
		}
		if err := session.Close(); err != nil {
			t.Fatal(err)
		}
		other := "--index-root"
		if flag == other {
			other = "--index"
		}
		if _, _, err := parseOptions([]string{other, path}, io.Discard); err == nil {
			t.Fatal("wrong index mode was accepted")
		}
		if flag == "--index-root" {
			meta, trees, err := loadIndex(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			meta.Kind = ""
			if err := writeIndex(context.Background(), path, meta, trees); err != nil {
				t.Fatal(err)
			}
			legacy := indexTestOptions(t, path)
			if legacy.indexKind != indexRoot {
				t.Fatal("legacy complete index was not recognized")
			}
		}
	}
}
