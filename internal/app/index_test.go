package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func indexTestOptions(t *testing.T, args ...string) options {
	t.Helper()
	opts, done, err := parseOptions(args, io.Discard)
	if err != nil || done {
		t.Fatalf("parse index options %v: %v", args, err)
	}
	return opts
}
func openTestIndex(t *testing.T, args ...string) (options, *indexSession) {
	t.Helper()
	opts := indexTestOptions(t, args...)
	session, err := openIndexSession(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	session.attach(&opts)
	return opts, session
}

func TestIndexOptionalPathAndStableAutomaticPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := incrementalRoot(t)
	writeFixture(t, root, "one.txt", "x")
	first := indexTestOptions(t, "--index-root", root, "-q", ".txt")
	second := indexTestOptions(t, root, "-q", ".bin size:+1G", "--index-root")
	third := indexTestOptions(t, root, "--index-root=auto", "-name", "*.jpg")
	if len(first.indexRequests) != 1 || first.indexRequests[0].path != second.indexRequests[0].path || first.indexRequests[0].path != third.indexRequests[0].path || filepath.Ext(first.indexRequests[0].path) != ".fo" {
		t.Fatal("automatic index names must depend on roots, not filters")
	}
	custom := filepath.Join(incrementalRoot(t), "custom.fo")
	explicit := indexTestOptions(t, "--index-root", custom, root, "--lang", "en")
	if len(explicit.indexRequests) != 1 || explicit.indexRequests[0].path != custom || explicit.targets[0].root != root {
		t.Fatal("optional path consumed a scan root or another flag")
	}
	_ = setLanguage("zh-CN")
}

func TestAutomaticIndexRejectsMissingFixedSource(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	installOfficialRulesFixture(t)
	if _, _, err := parseOptions([]string{"--index-root", "-q", "rule:wework"}, io.Discard); err == nil {
		t.Fatal("empty fixed sources need a clear indexing error")
	}
}

func TestIndexStoresUnfilteredRootsAndLoadsWithDifferentQuery(t *testing.T) {
	root := incrementalRoot(t)
	text := writeFixture(t, root, "visible.txt", "text")
	binary := writeFixture(t, root, "hidden.bin", "binary")
	nested := writeFixture(t, root, "nested/private.bin", "private")
	path := filepath.Join(t.TempDir(), "all.fo")
	opts, session := openTestIndex(t, root, "--index-root", path, "-q", ".txt")
	initial := opts.plan.scan(context.Background())
	assertScanPaths(t, initial, []string{text.path})
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	meta, trees, err := loadIndex(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Entries != 5 || meta.Queries[0].Query != opts.query || meta.Roots[0].Path != root || trees[root].children["hidden.bin"] == nil {
		t.Fatalf("index lost unfiltered data or provenance: %+v", meta)
	}
	if nativeWatchSupported {
		writeFixture(t, root, "hidden.bin", "changed but not reported to this session")
		if err := os.Chmod(filepath.Dir(nested.path), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Dir(nested.path), 0o700) })
	}
	loaded, reused := openTestIndex(t, "--index-root", path, "-q", ".bin")
	result := loaded.plan.scan(context.Background())
	assertScanPaths(t, result, []string{binary.path, nested.path})
	if nativeWatchSupported {
		for _, file := range result.files {
			if file.path == binary.path && file.size != binary.size {
				t.Fatal("loading walked the root instead of reusing the index")
			}
		}
	}
	if !slices.Equal(liveWatchScopes(loaded), []string{root}) {
		t.Fatal("watch scopes must be index roots")
	}
	if err := reused.Close(); err != nil {
		t.Fatal(err)
	}
	meta, err = indexHeader(path)
	if err != nil || len(meta.Queries) != 2 || meta.Queries[1].Query != loaded.query {
		t.Fatal("query history missing")
	}
	var summary bytes.Buffer
	if err := reused.printSummary(&summary); err != nil || !strings.Contains(summary.String(), reused.files[0].path) || !strings.Contains(summary.String(), "B") {
		t.Fatalf("index exit summary: %s %v", summary.String(), err)
	}
}

func TestIndexUpdatesFilesHiddenByCurrentFilter(t *testing.T) {
	root := incrementalRoot(t)
	text := writeFixture(t, root, "one.txt", "x")
	hidden := writeFixture(t, root, "hidden.bin", "old")
	path := filepath.Join(t.TempDir(), "data.fo")
	opts, session := openTestIndex(t, root, "--index-root", path, "-q", ".txt")
	initial := opts.plan.scan(context.Background())
	writeFixture(t, root, "hidden.bin", "updated binary")
	changes := fileChanges{Paths: []string{hidden.path}}
	updated := opts.plan.scanChanged(context.Background(), &changes, initial.targets)
	assertScanPaths(t, updated, []string{text.path})
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	meta, trees, err := loadIndex(context.Background(), path)
	if err != nil || trees[root].children["hidden.bin"].size != int64(len("updated binary")) {
		t.Fatalf("filtered-out changes were not persisted: %v", err)
	}
	if meta.Roots[0].Path != root {
		t.Fatal("query changed index coverage")
	}
}

func TestMultipleAutomaticIndexesAndExplicitFiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := incrementalRoot(t)
	left := writeFixture(t, base, "left/one.txt", "left")
	right := writeFixture(t, base, "right/two.txt", "right")
	opts, session := openTestIndex(t, filepath.Dir(left.path), filepath.Dir(right.path), "--index-root", "-q", ".txt")
	assertScanPaths(t, opts.plan.scan(context.Background()), []string{left.path, right.path})
	if len(opts.indexRequests) != 2 {
		t.Fatal("bare --index-root must reuse one file per root")
	}
	paths := []string{opts.indexRequests[0].path, opts.indexRequests[1].path}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, reused := openTestIndex(t, "--index-root", paths[0], "--index-root", paths[1], "-q", ".txt")
	assertScanPaths(t, loaded.plan.scan(context.Background()), []string{left.path, right.path})
	if err := reused.Close(); err != nil {
		t.Fatal(err)
	}
	positional := indexTestOptions(t, paths[0], paths[1], "-q", ".txt")
	if len(positional.indexRequests) != 2 || len(positional.targets) != 2 {
		t.Fatal("positional .fo roots were not loaded")
	}
}

func TestIndexIgnoresOwnFilesAndAtomicTemporaryFiles(t *testing.T) {
	root := incrementalRoot(t)
	file := writeFixture(t, root, "keep.txt", "x")
	input := filepath.Join(strings.TrimPrefix(root, "/private"), "inside.fo")
	opts, session := openTestIndex(t, root, "--index-root", input)
	path := session.files[0].path
	assertScanPaths(t, opts.plan.scan(context.Background()), []string{file.path})
	if err := session.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	changes := fileChanges{Rescan: true}
	assertScanPaths(t, opts.plan.scanChanged(context.Background(), &changes, opts.targets), []string{file.path})
	if !session.ignores(path) || !session.ignores(path+".lock") || !session.ignores(filepath.Join(root, ".inside.fo.tmp-123")) {
		t.Fatal("managed artifacts must not become index data")
	}
}

func TestNewIndexPathResolvesExistingSymlinkParents(t *testing.T) {
	root := incrementalRoot(t)
	parent := incrementalRoot(t)
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	resolved, err := absoluteIndexPath(filepath.Join(alias, "new", "index.fo"))
	if err != nil || resolved != filepath.Join(root, "new", "index.fo") {
		t.Fatalf("unresolved parent alias: %s %v", resolved, err)
	}
}

func TestIndexFileIdentityAndTimestampRoundTrip(t *testing.T) {
	root := incrementalRoot(t)
	file := writeFixture(t, root, "one.txt", "data")
	path := filepath.Join(t.TempDir(), "identity.fo")
	opts, session := openTestIndex(t, root, "--index-root", path)
	assertScanPaths(t, opts.plan.scan(context.Background()), []string{file.path})
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	_, trees, err := loadIndex(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	info := trees[root].children[file.name].info
	entry := fileEntry{path: file.path, name: file.name, size: info.Size(), modified: info.ModTime(), info: info}
	if _, err := validateForMove(entry); err != nil {
		t.Fatalf("loaded identity cannot be used for file operations: %v", err)
	}
	before, after := searchFileTimes(file.info), searchFileTimes(info)
	if !before.access.Equal(after.access) || !before.change.Equal(after.change) || !before.birth.Equal(after.birth) || !file.modified.Equal(info.ModTime()) {
		t.Fatal("file time precision was lost")
	}
	if err := os.Rename(file.path, file.path+".old"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, file.name, "replacement")
	if _, err := validateForMove(entry); err == nil {
		t.Fatal("replaced file passed loaded identity validation")
	}
}

func TestIndexCorruptionAndCancelledSavePreservePreviousFile(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "one.txt", "data")
	path := filepath.Join(t.TempDir(), "valid.fo")
	opts, session := openTestIndex(t, root, "--index-root", path)
	opts.plan.scan(context.Background())
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	meta, trees, err := loadIndex(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := writeIndex(ctx, path, meta, trees); err == nil {
		t.Fatal("cancelled save succeeded")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("cancelled save replaced the valid index")
	}
	after[len(after)-1] ^= 0x80
	if err := os.WriteFile(path, after, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadIndex(context.Background(), path); err == nil {
		t.Fatal("corrupt body was accepted")
	}
}

func TestIndexAutosavesAndLocksConcurrentWriters(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "one.txt", "data")
	path := filepath.Join(t.TempDir(), "auto.fo")
	opts, _ := openTestIndex(t, root, "--index-root", path)
	opts.plan.scan(context.Background())
	if other, err := openIndexSession(opts); err == nil {
		other.Close()
		t.Fatal("two writers acquired the same index")
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if _, err := indexHeader(path); err == nil {
				return
			}
		case <-deadline.C:
			t.Fatal("index did not save automatically")
		}
	}
}

func TestIndexedCommonNativePredicatesMatchFilesystem(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "one.txt", "data")
	writeFixture(t, root, "nested/two.bin", "binary")
	writeFixture(t, root, "skip/hidden.txt", "hidden")
	for _, predicates := range [][]string{
		{"-name", "*.txt"}, {"-path", "*/nested/*", "-size", "+2c"},
		{"-maxdepth", "1"}, {"-path", "*/skip", "-prune", "-o", "-type", "f"},
		{"(", "-name", "*.txt", "-o", "-name", "*.bin", ")", "!", "-path", "*/skip/*"},
	} {
		args := append([]string{root}, predicates...)
		plain := indexTestOptions(t, args...)
		want := plain.plan.scan(context.Background())
		args = append(args, "--index-root", filepath.Join(t.TempDir(), "native.fo"))
		indexed, _ := openTestIndex(t, args...)
		var paths []string
		for _, file := range want.files {
			paths = append(paths, file.path)
		}
		assertScanPaths(t, indexed.plan.scan(context.Background()), paths)
	}
}

func TestExistingIndexDoesNotRunSourceResolverBeforeFirstScreen(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "visible.txt", "fixture")
	path := filepath.Join(t.TempDir(), "ready.fo")
	opts, session := openTestIndex(t, root, "--index-root", path)
	if result := opts.plan.scan(context.Background()); result.err != nil {
		t.Fatal(result.err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "resolver-called")
	script := "touch " + shellQuote(marker) + "; printf '%s' " + shellQuote(fmt.Sprintf(`{"paths":[%q]}`, root))
	command, _ := json.Marshal(script)
	config := configFixture(t, t.TempDir(), "resolver.yaml", fmt.Sprintf("version: 1\nrules:\n  cached-source:\n    sources:\n      - roots:\n          mode: replace\n          resolver:\n            command: ['/bin/sh', '-c', %s]\n        select: {files: true}\n", command))
	indexTestOptions(t, "--index-root", path, "--rules-file", config, "-q", "rule:cached-source")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("source discovery delayed cached startup")
	}
}

func TestWeWorkSourceRootsUseIndependentAutomaticIndexes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	installOfficialRulesFixture(t)
	var roots []string
	for _, account := range []string{"account-a", "account-b"} {
		root := filepath.Join(home, "Library/Containers/com.tencent.WeWorkMac/Data/Documents/Profiles", account, "Caches")
		writeFixture(t, root, "photo.jpg", "photo")
		canonical, err := canonicalDirectory(root)
		if err != nil {
			t.Fatal(err)
		}
		roots = append(roots, canonical)
	}
	opts, session := openTestIndex(t, "--index-root", "-q", "rule:wework")
	if len(opts.indexRequests) != 2 {
		t.Fatalf("source roots not split: %d", len(opts.indexRequests))
	}
	for i, request := range opts.indexRequests {
		if len(request.meta.Roots) != 1 || request.meta.Roots[0].Path != roots[i] {
			t.Fatalf("wrong source root: %+v", request.meta.Roots)
		}
	}
	result := opts.plan.scan(context.Background())
	if result.err != nil || len(result.files) != 2 {
		t.Fatalf("query: %v, rows=%d", result.err, len(result.files))
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	loaded := indexTestOptions(t, "--index-root", "-q", "rule:wework !pack")
	for i, request := range loaded.indexRequests {
		if !request.existing || request.path != opts.indexRequests[i].path {
			t.Fatal("filter changed automatic index files")
		}
	}
	custom := indexTestOptions(t, "--index-root", filepath.Join(home, "both.fo"), "-q", "rule:wework")
	if len(custom.indexRequests) != 1 || len(custom.indexRequests[0].meta.Roots) != 2 {
		t.Fatal("one explicit .fo must retain both roots")
	}
	var output bytes.Buffer
	if err := Run([]string{"--index-root", "-q", "reule:wework", "--explain"}, &output); err == nil || !strings.Contains(err.Error(), "rule:") {
		t.Fatal("typo did not explain the correct operator")
	}
	output.Reset()
	if err := Run([]string{"--index-root", "-q", "rule:wework", "--explain"}, &output); err != nil || strings.Count(output.String(), "state: load existing") != 2 {
		t.Fatalf("existing index plan: %s %v", output.String(), err)
	}
}
