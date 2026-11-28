//go:build cgo

package app

import (
	"context"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"path/filepath"
	"testing"
)

func sqliteFixtureModel(t *testing.T, count int) model {
	t.Helper()
	root := incrementalRoot(t)
	for index := 0; index < count; index++ {
		writeFixture(t, root, fmt.Sprintf("file-%04d.txt", index), "data")
	}
	opts := indexTestOptions(t, root)
	opts.paged = true
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	next, _ := m.Update(result)
	m = next.(model)
	t.Cleanup(func() { m.rows.Close() })
	return m
}

func TestSQLiteModelNavigationDeleteAndQuickLookTarget(t *testing.T) {
	m := sqliteFixtureModel(t, 1000)
	if len(m.files) != 0 || m.visibleCount() != 1000 || m.totalCount() != 1000 {
		t.Fatal("runtime retained a full row array")
	}
	m = press(m, runes("100j"))
	file, exists := m.focusedFile()
	if !exists || file.name != "file-0100.txt" {
		t.Fatalf("wrong navigation target %s", file.name)
	}
	path := file.path
	m.applyTrashResult(trashResult{removed: []string{path}, sizes: map[string]int64{path: 4}})
	if m.visibleCount() != 999 || m.totalCount() != 999 || m.focusedPath() == path || m.trashedCount != 1 {
		t.Fatal("local delete did not update cursor/count")
	}
	if target := m.trashTargets(); len(target) != 1 || target[0].name != "file-0101.txt" {
		t.Fatal("next delete did not target the next stable row")
	}
	m = press(m, runes("p"))
	if !m.previewOpen || m.previewPath != m.focusedPath() {
		t.Fatal("Quick Look lost stable focus")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEnd})
	if m.cursor != 998 {
		t.Fatal("end navigation ignored global count")
	}
}

func TestSQLiteViewQueryAndSortRemainAsynchronous(t *testing.T) {
	m := sqliteFixtureModel(t, 100)
	m.query = "file-009"
	m.filterVisible("")
	command := m.startPagedView()
	if command == nil || !m.viewWorking || m.visibleCount() != 100 {
		t.Fatal("query blocked or replaced the old view")
	}
	drainPagedView(t, &m, command)
	if m.visibleCount() != 10 || m.viewWorking {
		t.Fatalf("query result count %d", m.visibleCount())
	}
	m.setSort(nameDescending)
	command = m.startPagedView()
	drainPagedView(t, &m, command)
	m.cursor = 0
	if file, _ := m.focusedFile(); file.name != "file-0099.txt" {
		t.Fatalf("sort result %s", file.name)
	}
}

func TestSQLitePayloadIdentityRoundTripAndRestore(t *testing.T) {
	m := sqliteFixtureModel(t, 3)
	file, _ := m.focusedFile()
	data, err := encodeSQLiteEntry(file)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeSQLiteEntry(file.path, file.size, file.modified.Unix(), int64(file.modified.Nanosecond()), data)
	if err != nil || !sameFileInfo(file.info, decoded.info) {
		t.Fatal("row payload lost file identity")
	}
	id, _ := m.rows.idForPath(context.Background(), file.path)
	m.pruneFiles([]string{file.path})
	restored, err := m.rows.restore(context.Background(), file)
	if err != nil || id != restored || !m.rowOrder.restore(restored) {
		t.Fatalf("restore changed the stable ID: %d/%d %v", id, restored, err)
	}
	if file.name != filepath.Base(file.path) {
		t.Fatal("invalid fixture")
	}
}

func drainPagedView(t *testing.T, m *model, command tea.Cmd) {
	t.Helper()
	batch := command().(tea.BatchMsg)
	done := make(chan struct{})
	go func() { batch[0](); close(done) }()
	for message := range m.viewStream {
		m.acceptPagedView(message)
	}
	<-done
}

func TestSQLiteTypingDebouncesAndStreamingRowsAreOperable(t *testing.T) {
	m := sqliteFixtureModel(t, 1000)
	m = press(m, runes("/"))
	next, _ := m.Update(runes("file-"))
	m = next.(model)
	stale := m.searchRevision
	next, _ = m.Update(runes("0"))
	m = next.(model)
	if m.viewWorking || m.visibleCount() != 1000 {
		t.Fatal("typing synchronously ran a query")
	}
	next, command := m.Update(searchDebounceMsg{stale})
	m = next.(model)
	if command != nil || m.viewWorking {
		t.Fatal("stale debounce ran a query")
	}
	next, command = m.Update(searchDebounceMsg{m.searchRevision})
	m = next.(model)
	batch := command().(tea.BatchMsg)
	done := make(chan struct{})
	go func() { batch[0](); close(done) }()
	first := <-m.viewStream
	m.acceptPagedView(first)
	if !first.partial || m.visibleCount() == 0 || !m.viewWorking {
		t.Fatal("first matches must appear before completion")
	}
	file, _ := m.focusedFile()
	m.pruneFiles([]string{file.path})
	for message := range m.viewStream {
		m.acceptPagedView(message)
	}
	<-done
	if m.visibleCount() != 999 || m.focusedPath() == file.path {
		t.Fatal("stream resurrected a locally removed row")
	}
}
func TestSQLiteIndexPreviewOpensBeforeInventoryLoads(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "visible.txt", "contents")
	path := filepath.Join(t.TempDir(), "fast.fo")
	opts, session := openTestIndex(t, root, "--index", path)
	opts.paged = true
	m := newModel(opts)
	defer m.cancelScan()
	defer m.preview.Close()
	result := m.scanPaged(nil)
	if result.err != nil {
		t.Fatal(result.err)
	}
	m.applyPagedResult(result)
	defer m.rows.Close()
	if command := m.saveStartupPreview(); command == nil {
		t.Fatal("no preview save")
	} else {
		command()
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, reused := openTestIndex(t, root, "--index", path)
	loaded.paged = true
	loaded.collectPath += "-another-start-time"
	reopened := newModel(loaded)
	defer reopened.cancelScan()
	defer reopened.preview.Close()
	if !reopened.startupCached || reopened.visibleCount() != 1 || reused.loaded || !reopened.scanning {
		t.Fatal("startup waited for full index or failed to show cached rows")
	}
	if reopened.focusedPath() != filepath.Join(root, "visible.txt") {
		t.Fatal("wrong cached row")
	}
}

func TestSQLiteCoalescedSlashAndTypingPreserveEveryCharacter(t *testing.T) {
	m := sqliteFixtureModel(t, 100)
	next, _ := m.Update(runes("/file-009"))
	m = next.(model)
	if m.query != "file-009" || m.searchCursor != len(m.query) || !m.searching {
		t.Fatalf("lost coalesced input: %q", m.query)
	}
}

func TestSQLiteIncrementalRefreshKeepsStableIDsAndOtherRows(t *testing.T) {
	m := sqliteFixtureModel(t, 10)
	path := filepath.Join(m.opts.root, "file-0003.txt")
	before, err := m.rows.idForPath(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, m.opts.root, "file-0003.txt", "updated contents")
	result := m.scanPaged(&fileChanges{Paths: []string{path}})
	if result.err != nil || result.store != m.rows || result.order.count != 10 {
		t.Fatalf("incremental refresh rebuilt/lost store: %v", result.err)
	}
	after, _ := m.rows.idForPath(context.Background(), path)
	file, err := m.rows.get(context.Background(), after)
	if after != before || err != nil || file.size != int64(len("updated contents")) {
		t.Fatal("incremental update lost identity or metadata")
	}
}

func TestPartialScanSnapshotCanBeReopenedWithoutLoadingFullIndex(t *testing.T) {
	root := incrementalRoot(t)
	for i := 0; i < 10; i++ {
		writeFixture(t, root, fmt.Sprintf("file-%02d.txt", i), "fixture")
	}
	path := filepath.Join(t.TempDir(), "partial.fo")
	opts, session := openTestIndex(t, root, "--index", path)
	initial := opts.plan.scan(context.Background())
	if initial.err != nil {
		t.Fatal(initial.err)
	}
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
	collector := &scanPreviewCollector{progress: m.scanProgress, writer: writer, ctx: m.scanCtx}
	m.scanProgress.registerScanStore(store)
	writer.observe = collector.append
	for _, file := range initial.files[:3] {
		writer.append(file)
	}
	if err := collector.checkpoint(); err != nil {
		t.Fatal(err)
	}
	m.applyScanPreview()
	if m.visibleCount() != 3 || !m.scanning {
		t.Fatal("missing partial results")
	}
	m.cancelScan()
	writer.tx.Rollback()
	if command := m.saveStartupPreview(); command == nil {
		t.Fatal("partial preview was not saved")
	} else {
		command()
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	loaded, reused := openTestIndex(t, "--index", path)
	loaded.paged = true
	preview, _ := reused.startupPreview(loaded)
	if preview == nil || !preview.Partial {
		t.Fatal("partial cache was lost or marked complete")
	}
	reopened := newModel(loaded)
	defer reopened.cancelScan()
	defer reopened.preview.Close()
	if !reopened.startupCached || reopened.visibleCount() != 3 || reused.loaded {
		t.Fatal("reopening partial cache waited for the full index")
	}
}

func TestCachedRowsFromEverySourceAreMaterializedFirst(t *testing.T) {
	root := incrementalRoot(t)
	left := writeFixture(t, root, "left/priority.txt", "priority-left")
	right := writeFixture(t, root, "right/priority.txt", "priority-right")
	for i := 0; i < 100; i++ {
		writeFixture(t, root, fmt.Sprintf("left/ordinary-%03d.txt", i), "x")
	}
	opts, _ := openTestIndex(t, filepath.Dir(left.path), filepath.Dir(right.path), "--index-root", filepath.Join(t.TempDir(), "both.fo"))
	store, err := openSQLiteList()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	writer, err := store.writer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { writer.tx.Rollback(); writer.insert.Close() }()
	var first []string
	writer.observe = func(file fileEntry) error {
		if len(first) < 2 {
			first = append(first, file.path)
		}
		return nil
	}
	ctx := context.WithValue(context.Background(), sqliteSinkKey{}, writer)
	ctx = context.WithValue(ctx, indexPriorityKey{}, []string{left.path, right.path})
	result := opts.plan.scan(ctx)
	if result.err != nil {
		t.Fatal(result.err)
	}
	if err := writer.finish(ctx); err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0] != left.path || first[1] != right.path {
		t.Fatalf("cached rows were delayed behind an entire source: %v", first)
	}
	count, bytes, _ := store.statistics()
	if count != 102 || bytes != 100+left.size+right.size || result.bytes != bytes {
		t.Fatalf("priority traversal duplicated or lost files: count=%d bytes=%d/%d", count, result.bytes, bytes)
	}
}
