//go:build cgo

package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"testing"
	"time"
)

func TestScanPublishesGrowingSortedListsBeforeCompletion(t *testing.T) {
	m := newModel(options{paged: true})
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
	collector := &scanPreviewCollector{progress: m.scanProgress, writer: writer, ctx: m.scanCtx}
	m.scanProgress.registerScanStore(store)
	writer.observe = collector.append
	appendRows := func(first, last int) {
		t.Helper()
		for i := first; i <= last; i++ {
			name := fmt.Sprintf("file-%04d.txt", i)
			writer.append(fileEntry{path: "/fixture/" + name, name: name, size: int64(i), modified: time.Unix(1700000000, 0), info: &indexedFileInfo{name: name, mode: 0644, size: int64(i), modified: time.Unix(1700000000, 0), inode: uint64(i)}})
			if writer.err != nil {
				t.Fatal(writer.err)
			}
		}
		if err := collector.checkpoint(); err != nil {
			t.Fatal(err)
		}
		m.applyScanPreview()
	}
	appendRows(1, 256)
	if m.visibleCount() != 256 || !m.scanning {
		t.Fatal("first partial list")
	}
	m.moveCursor(100)
	m.userNavigated = true
	focus := m.focusedPath()
	appendRows(257, 512)
	if m.visibleCount() != 512 || !m.scanning || m.focusedPath() != focus || m.cursor <= 256 {
		t.Fatal("partial list stopped at 256 or lost focus")
	}
	appendRows(513, 768)
	if m.visibleCount() != 768 || len(m.files) != 0 {
		t.Fatal("partial list must grow using IDs and disk rows")
	}
	m.query = "file-08"
	m.filterVisible("")
	m.updateScanFilter()
	appendRows(769, 896)
	if m.visibleCount() != 97 {
		t.Fatalf("new query was not applied during scanning: %d", m.visibleCount())
	}
	if file, ok := m.focusedFile(); !ok || !m.searchFilter.matches(file) {
		t.Fatal("partial list contains an old-query row")
	}
	m.cancelScan()
	writer.tx.Rollback()
	if m.scanProgress.abandonScanStore(store) {
		t.Fatal("cancel closed a database already owned by the UI")
	}
	if _, ok := m.focusedFile(); !ok {
		t.Fatal("cancel lost committed partial results")
	}
}
func TestCanceledUnpublishedScanDoesNotAdoptClosedRows(t *testing.T) {
	m := newModel(options{paged: true})
	defer m.cancelScan()
	defer m.preview.Close()
	store, err := openSQLiteList()
	if err != nil {
		t.Fatal(err)
	}
	m.scanProgress.registerScanStore(store)
	m.scanProgress.preview.Store(&scanPreviewSnapshot{store: store, order: newRowOrder(nil)})
	if !m.scanProgress.abandonScanStore(store) {
		t.Fatal("unpublished store must be discarded")
	}
	store.Close()
	m.applyScanPreview()
	if m.rows != nil {
		t.Fatal("adopted a discarded database")
	}
}

func TestCancelIndexedScanDoesNotAllocateRemainingPaths(t *testing.T) {
	root := incrementalRoot(t)
	leaf := &directoryNode{info: &indexedFileInfo{name: "entry", mode: 0644, size: 1, inode: 1}}
	tree := &directoryNode{info: &indexedFileInfo{name: "fixture", mode: fs.ModeDir | 0755, inode: 2}, children: make(map[string]*directoryNode, 100000)}
	for i := 0; i < 100000; i++ {
		tree.children[fmt.Sprintf("file-%06d", i)] = leaf
	}
	catalog, err := newRuleCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := newQueryPlan("", catalog, findQuery{})
	if err != nil {
		t.Fatal(err)
	}
	plan.roots = []scanTarget{{root: root, findRoot: root}}
	plan.index = &indexSession{ctx: context.Background(), roots: []string{root}, trees: map[string]*directoryNode{root: tree}, complete: map[string]bool{root: true}, loaded: true, initialized: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := openSQLiteList()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	writer, err := store.writer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { writer.tx.Rollback(); writer.insert.Close() }()
	writer.observe = func(fileEntry) error { cancel(); return context.Canceled }
	ctx = context.WithValue(ctx, sqliteSinkKey{}, writer)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result := plan.scanChanged(ctx, &fileChanges{}, nil)
	runtime.ReadMemStats(&after)
	if !errors.Is(result.err, context.Canceled) {
		t.Fatal(result.err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 1<<20 {
		t.Fatalf("cancel allocated remaining directory paths: %d bytes", allocated)
	}
}
