//go:build darwin && cgo

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func runRowOperation(t *testing.T, m *model, command tea.Cmd) {
	t.Helper()
	// scheduleFileOperation wraps the command in another batch when no refresh
	// needs cancellation. The operation itself always has one worker and reader.
	var batch tea.BatchMsg
	outer := command().(tea.BatchMsg)
	for _, cmd := range outer {
		if msg := cmd(); msg != nil {
			if nested, ok := msg.(tea.BatchMsg); ok {
				batch = nested
				break
			}
		}
	}
	if batch == nil {
		t.Fatal("no operation batch")
	}
	operation := m.activeOperation
	done := make(chan struct{})
	go func() { batch[0](); close(done) }()
	for message := range operation.messages {
		m.acceptRowOperation(message)
	}
	<-done
}
func TestSQLiteBulkCollectionAndJournalUndo(t *testing.T) {
	m := sqliteFixtureModel(t, 75)
	defer m.closeUndoJournals()
	m.collectPath = filepath.Join(t.TempDir(), "collected")
	m.toggleAllVisible()
	command := m.startSelection()
	result := command().(selectionResult)
	m.rowSelection = result.selected
	m.selectionWorking = false
	if m.selectionCount() != 75 || len(m.selected) != 0 {
		t.Fatal("all selection materialized paths")
	}
	command = m.beginRowOperation(collectMove, nil)
	runRowOperation(t, &m, command)
	if m.visibleCount() != 0 || m.collectedCount != 75 || len(m.undoSteps) != 1 || m.undoJournals[0] == nil || len(m.undoSteps[0]) != 0 {
		t.Fatal("collection did not use one bounded undo operation")
	}
	journalPath := m.undoJournals[0].path
	next, command := m.undoLastMove()
	m = next.(model)
	runRowOperation(t, &m, command)
	if m.visibleCount() != 75 || m.collectedCount != 0 || len(m.undoSteps) != 0 {
		t.Fatalf("journal undo count=%d collected=%d steps=%d status=%s", m.visibleCount(), m.collectedCount, len(m.undoSteps), m.status)
	}
	if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
		t.Fatal("journal not cleaned")
	}
}

func TestSQLiteTrashJournalUndo(t *testing.T) {
	if os.Getenv("FINDO_TEST_TRASH") != "1" {
		t.Skip("set FINDO_TEST_TRASH=1; only test-created files are moved")
	}
	m := sqliteFixtureModel(t, 3)
	defer m.closeUndoJournals()
	file, _ := m.focusedFile()
	command := m.beginRowOperation(trashMove, nil)
	runRowOperation(t, &m, command)
	if m.visibleCount() != 2 || m.trashedCount != 1 || len(m.undoSteps) != 1 {
		t.Fatalf("trash failed: %s", m.status)
	}
	next, command := m.undoLastMove()
	m = next.(model)
	runRowOperation(t, &m, command)
	if m.visibleCount() != 3 || m.trashedCount != 0 || len(m.undoSteps) != 0 {
		t.Fatalf("undo failed: %s", m.status)
	}
	if _, err := os.Stat(file.path); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteCollectionPreemptsInitialPartialScan(t *testing.T) {
	root := incrementalRoot(t)
	for i := 0; i < 5; i++ {
		writeFixture(t, root, fmt.Sprintf("partial-%d.txt", i), "fixture")
	}
	opts := indexTestOptions(t, root)
	initial := opts.plan.scan(context.Background())
	if initial.err != nil {
		t.Fatal(initial.err)
	}
	opts.paged = true
	m := newModel(opts)
	defer m.cancelScan()
	defer m.preview.Close()
	defer m.closeUndoJournals()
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
	focused, _ := m.focusedFile()
	m.collectPath = filepath.Join(t.TempDir(), "collection")
	if command := m.beginRowOperation(collectMove, nil); command != nil || m.pendingFileCommand == nil {
		t.Fatal("file operation did not preempt scanning")
	}
	writer.tx.Rollback()
	next, command := m.Update(scanResult{generation: 0, err: m.scanCtx.Err()})
	m = next.(model)
	if command == nil || m.scanning {
		t.Fatal("canceled scan did not release the operation")
	}
	runRowOperation(t, &m, tea.Batch(command, tickCommand()))
	if m.visibleCount() != 2 || m.collectedCount != 1 {
		t.Fatalf("partial collect: %s", m.status)
	}
	if _, err := os.Stat(focused.path); !os.IsNotExist(err) {
		t.Fatal("file was not collected")
	}
	next, command = m.undoLastMove()
	m = next.(model)
	runRowOperation(t, &m, command)
	if m.visibleCount() != 3 || m.collectedCount != 0 {
		t.Fatalf("partial undo: %s", m.status)
	}
	if _, err := os.Stat(focused.path); err != nil {
		t.Fatal(err)
	}
}
