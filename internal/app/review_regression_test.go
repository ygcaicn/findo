package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIndexSaveFailureDoesNotStarveOtherFiles(t *testing.T) {
	left, right := incrementalRoot(t), incrementalRoot(t)
	writeFixture(t, left, "a.txt", "a")
	writeFixture(t, right, "b.txt", "b")
	directory := t.TempDir()
	opts, session := openTestIndex(t, left, right, "--index-root", filepath.Join(directory, "a.fo"))
	// One explicit index covers both roots; split its coverage into two files.
	first := session.files[0]
	second := &indexFile{path: filepath.Join(directory, "b.fo"), meta: first.meta, revision: 1}
	second.meta.Roots = append([]indexRootMetadata(nil), first.meta.Roots...)
	session.files = append(session.files, second)
	if result := opts.plan.scan(context.Background()); result.err != nil {
		t.Fatal(result.err)
	}
	if err := os.Remove(first.path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Mkdir(first.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := session.save(context.Background()); err == nil {
		t.Fatal("expected first save to fail")
	}
	meta, _, err := loadIndex(context.Background(), second.path)
	if err != nil || !meta.Complete || second.saved != second.revision {
		t.Fatalf("later index was starved: %+v %v", meta, err)
	}
	// The synthetic file has no OS lock; remove it before the session cleanup.
	session.files = session.files[:1]
	if err := os.Remove(first.path); err != nil {
		t.Fatal(err)
	}
}

func TestIndexMissingRootPreservesLastSnapshot(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "keep.txt", "keep")
	path := filepath.Join(t.TempDir(), "root.fo")
	opts, session := openTestIndex(t, root, "--index-root", path)
	if result := opts.plan.scan(context.Background()); result.err != nil {
		t.Fatal(result.err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	loaded, reopened := openTestIndex(t, "--index-root", path)
	offline := root + ".offline"
	if err := os.Rename(root, offline); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(offline, root) })
	if result := loaded.plan.scan(context.Background()); result.err == nil {
		t.Fatal("missing root silently succeeded")
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	meta, trees, err := loadIndex(context.Background(), path)
	if err != nil || !meta.Complete || trees[root].children["keep.txt"] == nil {
		t.Fatalf("lost cached entries: %v", err)
	}
	after, _ := os.ReadFile(path)
	if len(before) == 0 || len(after) == 0 {
		t.Fatal("empty index")
	}
}

func TestCancelledInitialIndexPersistsPartialAndRebuilds(t *testing.T) {
	root := incrementalRoot(t)
	for _, name := range []string{"a", "b", "c", "d"} {
		writeFixture(t, root, name+"/one.txt", name)
	}
	path := filepath.Join(t.TempDir(), "partial.fo")
	_, session := openTestIndex(t, root, "--index-root", path)
	ctx, cancel := context.WithCancel(context.Background())
	seen := 0
	ctx = context.WithValue(ctx, indexIgnoreKey{}, func(string) bool {
		seen++
		if seen == 5 {
			cancel()
		}
		return false
	})
	_, err := readIndexCheckpoint(ctx, root, func(node *directoryNode) { session.checkpoint(root, node) })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation: %v", err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	meta, _, err := loadIndex(context.Background(), path)
	if err != nil || meta.Complete || meta.Entries < 2 {
		t.Fatalf("partial scan not persisted: %+v %v", meta, err)
	}
	opts, rebuilt := openTestIndex(t, "--index-root", path)
	result := opts.plan.scan(context.Background())
	if result.err != nil || len(result.files) != 4 {
		t.Fatalf("partial file not rebuilt: %d %v", len(result.files), result.err)
	}
	if err := rebuilt.Close(); err != nil {
		t.Fatal(err)
	}
	meta, err = indexHeader(path)
	if err != nil || !meta.Complete {
		t.Fatalf("completion not saved: %v", err)
	}
}

func TestIndexAutomaticSaveThrottlesButFinalSaveFlushes(t *testing.T) {
	root := incrementalRoot(t)
	file := writeFixture(t, root, "one.txt", "old")
	opts, session := openTestIndex(t, root, "--index-root", filepath.Join(t.TempDir(), "throttle.fo"))
	if result := opts.plan.scan(context.Background()); result.err != nil {
		t.Fatal(result.err)
	}
	now := time.Now()
	if err := session.saveAt(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	saved := session.files[0].saved
	writeFixture(t, root, "one.txt", "changed")
	if err := session.refresh(context.Background(), &fileChanges{Paths: []string{file.path}}); err != nil {
		t.Fatal(err)
	}
	if err := session.saveAt(context.Background(), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if session.files[0].saved != saved || saved == session.files[0].revision {
		t.Fatal("automatic save ignored throttle")
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	_, trees, err := loadIndex(context.Background(), session.files[0].path)
	if err != nil || trees[root].children[file.name].size != 7 {
		t.Fatalf("final save did not flush: %v", err)
	}
}

func TestIndexNoOpEventDoesNotDirtySnapshot(t *testing.T) {
	root := incrementalRoot(t)
	file := writeFixture(t, root, "one.txt", "same")
	opts, session := openTestIndex(t, root, "--index-root", filepath.Join(t.TempDir(), "noop.fo"))
	opts.plan.scan(context.Background())
	revision := session.files[0].revision
	if err := session.refresh(context.Background(), &fileChanges{Paths: []string{file.path}, Flags: map[string]uint32{file.path: 0x1000}}); err != nil {
		t.Fatal(err)
	}
	if session.files[0].revision != revision {
		t.Fatal("unchanged metadata dirtied the index")
	}
}

func TestCachedViewKeepsGlobalCountsAndSelectionBytes(t *testing.T) {
	m := fixtureModel(t)
	m.startupCached = true
	m.sqliteStats = &sqliteViewStats{total: 1234567, visible: 12000}
	m.directoryCount, m.visibleDirectoryCount = 400, 400
	m.selected[m.files[0].path] = true
	m.width = 240
	view := m.View()
	if !strings.Contains(view, "12000/1234567") || !strings.Contains(view, "文件 11600") || !strings.Contains(view, "已选 1 ("+formatBytes(m.files[0].size)+")") {
		t.Fatalf("invalid cached summary: %s", view)
	}
}

func TestFindFollowFlagsRetainSymlinkTargets(t *testing.T) {
	root := incrementalRoot(t)
	file := writeFixture(t, root, "original.txt", "data")
	link := filepath.Join(root, "linked.txt")
	if err := os.Symlink(file.path, link); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		flags []string
		root  string
		count int
	}{
		{[]string{"-L"}, root, 2}, {[]string{"-H"}, root, 1}, {[]string{"-H"}, link, 1}, {[]string{"-L", "-P"}, root, 1},
	} {
		result := scanWithFind(context.Background(), test.root, findQuery{flags: test.flags}, fileFilter{})
		if result.err != nil || len(result.files) != test.count {
			t.Fatalf("%v %s: count %d err %v", test.flags, test.root, len(result.files), result.err)
		}
	}
}

func TestNegatedRootsRuleKeepsFilesOutsideRulePaths(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "cache/inside.txt", "inside")
	outside := writeFixture(t, root, "outside.txt", "outside")
	config := writeQueryRules(t, []map[string]any{{"id": "cache-text", "name": "cache text", "rules": []map[string]any{{"name": "text", "scope": "roots", "paths": []string{"cache"}, "include": []string{"txt"}}}}})
	_, result := scanQueryOptions(t, root, "--rules-file", config, "-name", "*.txt", "-q", "!rule:cache-text")
	assertScanPaths(t, result, []string{outside.path})
}

func TestRestoreValidationRejectsParentSymlinksWithoutCreatingPaths(t *testing.T) {
	root := incrementalRoot(t)
	stored := writeFixture(t, root, "stored/one.txt", "data")
	item := movedFile{path: filepath.Join(root, "missing/parent/one.txt"), storedPath: stored.path, info: stored.info, entry: stored}
	if err := validateForRestore(item); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "missing")); !os.IsNotExist(err) {
		t.Fatal("validation created parents")
	}
	out := incrementalRoot(t)
	if err := os.Symlink(out, filepath.Join(root, "missing")); err != nil {
		t.Fatal(err)
	}
	if err := validateForRestore(item); err == nil {
		t.Fatal("destination parent symlink accepted")
	}
	item.path = filepath.Join(root, "target.txt")
	item.storedPath = filepath.Join(root, "missing", "one.txt")
	if err := validateForRestore(item); err == nil {
		t.Fatal("stored parent symlink accepted")
	}
}

func TestUndoJournalSurvivesRestartAndPreservesRawPathBytes(t *testing.T) {
	root := incrementalRoot(t)
	stored := writeFixture(t, root, "stored/valid.txt", "data")
	m := model{opts: options{previewStatePath: filepath.Join(t.TempDir(), "preview.json")}}
	journal, err := newUndoJournal(m.undoDirectory())
	if err != nil {
		t.Fatal(err)
	}
	item := movedFile{path: filepath.Join(root, "original-\xff.txt"), storedPath: stored.path, info: stored.info, entry: stored}
	if err := journal.append([]movedFile{item}); err != nil {
		t.Fatal(err)
	}
	if err := journal.finish(); err != nil {
		t.Fatal(err)
	}
	// An active journal cannot be claimed by a second process/model.
	if err := m.loadUndoJournals(); err != nil || len(m.undoSteps) != 0 {
		t.Fatalf("active journal was claimed: %v", err)
	}
	journal.release()
	if err := m.loadUndoJournals(); err != nil || len(m.undoSteps) != 1 {
		t.Fatalf("history lost after restart: %v", err)
	}
	defer m.undoJournals[0].close()
	if err := m.undoJournals[0].batches(func(items []movedFile) {
		if len(items) != 1 || items[0].path != item.path || items[0].storedPath != item.storedPath {
			t.Fatalf("path bytes changed: %+v", items)
		}
	}); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(indexRootMetadata{Path: root + "/\xff"})
	var decoded indexRootMetadata
	if err != nil || json.Unmarshal(data, &decoded) != nil || decoded.Path != root+"/\xff" {
		t.Fatal("index root bytes changed")
	}
}

func TestPreviewCloseDoesNotWaitForHostPreparation(t *testing.T) {
	p := newPreviewController()
	entered, release := make(chan struct{}), make(chan struct{})
	p.command = func() (*exec.Cmd, error) { close(entered); <-release; return nil, errors.New("preparation stopped") }
	id := p.request()
	result := make(chan previewStarted, 1)
	go func() { result <- p.apply(id, "fixture") }()
	<-entered
	closed := make(chan struct{})
	go func() { p.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("Close blocked on preparation")
	}
	close(release)
	if got := <-result; got.process != nil || got.err != nil {
		t.Fatalf("retired request started: %+v", got)
	}
}

func TestIndexPreviewPathJSONRetainsInvalidUTF8(t *testing.T) {
	path := "raw-\xff\xfe.txt"
	data, err := json.Marshal(indexPreviewRow{Path: jsonPath(path)})
	var row indexPreviewRow
	if err != nil || json.Unmarshal(data, &row) != nil || string(row.Path) != path || bytes.Contains(data, []byte("\\ufffd")) {
		t.Fatal("preview corrupted raw filename")
	}
}

func TestQueryIndexCheckpointRemainsIncompleteUntilRescan(t *testing.T) {
	root := incrementalRoot(t)
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		writeFixture(t, root, name, "data")
	}
	path := filepath.Join(t.TempDir(), "query.fo")
	opts, session := openTestIndex(t, root, "--index", path)
	opts.paged = true
	m := newModel(opts)
	defer m.cancelScan()
	defer m.preview.Close()
	store, err := openSQLiteList()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	writer, err := store.writer(m.scanCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { writer.tx.Rollback(); writer.insert.Close() }()
	collector := &scanPreviewCollector{progress: m.scanProgress, writer: writer, ctx: m.scanCtx, firstBatch: 10, index: session}
	writer.observe = collector.append
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		writer.append(fileEntry{path: filepath.Join(root, name), name: name, info: info, size: info.Size(), modified: info.ModTime()})
	}
	if err := collector.checkpoint(); err != nil {
		t.Fatal(err)
	}
	meta, err := indexHeader(path)
	if err != nil || meta.Complete || meta.Entries != 3 {
		t.Fatalf("query checkpoint: %+v %v", meta, err)
	}
	writer.tx.Rollback()
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, reopened := openTestIndex(t, "--index", path)
	result := loaded.plan.scan(context.Background())
	if result.err != nil || len(result.files) != 4 {
		t.Fatalf("incomplete query was not rescanned: %d %v", len(result.files), result.err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	meta, err = indexHeader(path)
	if err != nil || !meta.Complete {
		t.Fatalf("completion not saved: %v", err)
	}
}

func TestQueryIndexThrottlesRefreshAndFlushesOnClose(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "one.txt", "first")
	path := filepath.Join(t.TempDir(), "query.fo")
	opts, session := openTestIndex(t, root, "--index", path)
	opts.paged = true
	m := newModel(opts)
	defer m.cancelScan()
	defer m.preview.Close()
	first := m.scanPaged(nil)
	if first.err != nil {
		t.Fatal(first.err)
	}
	defer first.store.Close()
	writeFixture(t, root, "two.txt", "second")
	second := m.scanPaged(nil)
	if second.err != nil {
		t.Fatal(second.err)
	}
	defer second.store.Close()
	meta, err := indexHeader(path)
	if err != nil || meta.Entries != 1 {
		t.Fatalf("refresh bypassed throttle: %+v %v", meta, err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	count := 0
	meta, err = loadQueryIndex(context.Background(), path, func(fileEntry) { count++ })
	if err != nil || !meta.Complete || count != 2 {
		t.Fatalf("final query snapshot not flushed: %+v %d %v", meta, count, err)
	}
}
