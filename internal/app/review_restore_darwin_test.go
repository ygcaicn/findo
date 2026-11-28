//go:build darwin && cgo

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestoreParentsBeforeChildrenAcrossJournalBatches(t *testing.T) {
	root := incrementalRoot(t)
	directory := filepath.Join(root, "original/parent")
	collection := filepath.Join(root, "collection")
	var items []movedFile
	for i := 0; i < 60; i++ {
		file := writeFixture(t, directory, fmt.Sprintf("%02d.txt", i), "restore me")
		result := collectFiles([]fileEntry{file}, collection, time.Now())
		if len(result.items) != 1 {
			t.Fatalf("collect: %+v", result.failures)
		}
		items = append(items, result.items...)
	}
	info, err := os.Lstat(directory)
	if err != nil {
		t.Fatal(err)
	}
	result := collectFiles([]fileEntry{{path: directory, name: info.Name(), info: info}}, collection, time.Now())
	if len(result.items) != 1 {
		t.Fatalf("collect parent: %+v", result.failures)
	}
	items = append(items, result.items...)
	journal, err := newUndoJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer journal.close()
	if err := journal.append(items); err != nil {
		t.Fatal(err)
	}
	if err := journal.finish(); err != nil {
		t.Fatal(err)
	}
	restored := 0
	if err := journal.batches(func(batch []movedFile) {
		result := restoreFiles(batch)
		if len(result.failures) != 0 {
			t.Fatalf("restore: %+v", result.failures)
		}
		restored += len(result.items)
	}); err != nil {
		t.Fatal(err)
	}
	if restored != 61 {
		t.Fatalf("restored %d of 61", restored)
	}
	for i := 0; i < 60; i++ {
		data, err := os.ReadFile(filepath.Join(directory, fmt.Sprintf("%02d.txt", i)))
		if err != nil || string(data) != "restore me" {
			t.Fatalf("lost file %d: %v", i, err)
		}
	}
	// Replaying the retained journal after a crash must not block children on
	// already restored parent records or report them as new conflicts.
	if err := journal.batches(func(batch []movedFile) {
		if result := restoreFiles(batch); len(result.failures) != 0 || len(result.items) != 0 {
			t.Fatalf("replay was not idempotent: %+v", result)
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNativeRestoreRejectsSymlinkParentAtMoveTime(t *testing.T) {
	root, hijacked := incrementalRoot(t), incrementalRoot(t)
	stored := writeFixture(t, root, "stored/data.txt", "safe data")
	parent := filepath.Join(root, "parent")
	if err := os.Symlink(hijacked, parent); err != nil {
		t.Fatal(err)
	}
	// Call the native mover directly to exercise the protection after Go's
	// validation (as if a parent was swapped just after that validation).
	item := movedFile{path: filepath.Join(parent, "data.txt"), storedPath: stored.path, info: stored.info, entry: stored}
	result := systemRestore([]movedFile{item})
	if len(result.items) != 0 || len(result.failures) != 1 {
		t.Fatalf("native mover followed symlink: %+v", result)
	}
	if _, err := os.Lstat(filepath.Join(hijacked, "data.txt")); !os.IsNotExist(err) {
		t.Fatal("restored into hijacked directory")
	}
	if _, err := os.Lstat(stored.path); err != nil {
		t.Fatal("lost stored file")
	}
}

func TestNativeRestoreAcrossVolumes(t *testing.T) {
	volume := os.Getenv("FINDO_TEST_RESTORE_VOLUME")
	if volume == "" {
		t.Skip("set FINDO_TEST_RESTORE_VOLUME to a separate writable test volume")
	}
	collection, err := os.MkdirTemp(volume, "findo-restore-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(collection)
	root := incrementalRoot(t)
	directory := filepath.Join(root, "original")
	writeFixture(t, directory, "nested/payload.txt", "cross-volume data")
	if err := os.Mkdir(filepath.Join(directory, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nested/payload.txt", filepath.Join(directory, "link")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(directory)
	if err != nil {
		t.Fatal(err)
	}
	result := collectFiles([]fileEntry{{path: directory, name: info.Name(), info: info}}, collection, time.Now())
	if len(result.items) != 1 {
		t.Fatalf("cross-volume collection: %+v", result.failures)
	}
	a, _, _ := fileIdentity(info)
	b, _, _ := fileIdentity(result.items[0].info)
	if a == b {
		t.Fatal("test volume is on the same filesystem")
	}
	restored := restoreFiles(result.items)
	if len(restored.items) != 1 || len(restored.failures) > 0 {
		t.Fatalf("cross-volume restore: %+v", restored.failures)
	}
	data, err := os.ReadFile(filepath.Join(directory, "nested/payload.txt"))
	if err != nil || string(data) != "cross-volume data" {
		t.Fatalf("restored data: %v", err)
	}
	if target, err := os.Readlink(filepath.Join(directory, "link")); err != nil || target != "nested/payload.txt" {
		t.Fatalf("restored symlink: %s %v", target, err)
	}
	if info, err := os.Stat(filepath.Join(directory, "empty")); err != nil || !info.IsDir() {
		t.Fatalf("restored empty directory: %v", err)
	}
	if _, err := os.Lstat(result.items[0].storedPath); !os.IsNotExist(err) {
		t.Fatalf("stored source not removed: %v", err)
	}
}

func TestJournalWriteFailureStopsFurtherMovesAndKeepsUndo(t *testing.T) {
	m := sqliteFixtureModel(t, 75)
	m.opts.previewStatePath = filepath.Join(t.TempDir(), "preview.json")
	defer m.closeUndoJournals()
	m.collectPath = filepath.Join(t.TempDir(), "collected")
	m.toggleAllVisible()
	selection := m.startSelection()().(selectionResult)
	m.rowSelection, m.selectionWorking = selection.selected, false
	command := m.beginRowOperation(collectMove, nil)
	if err := m.activeOperation.journal.file.Close(); err != nil {
		t.Fatal(err)
	}
	runRowOperation(t, &m, command)
	if !m.statusErr || m.collectedCount != 32 || len(m.undoSteps) != 1 || len(m.undoSteps[0]) != 32 {
		t.Fatalf("failed record silently lost recovery or continued moving: count=%d steps=%d status=%s", m.collectedCount, len(m.undoSteps), m.status)
	}
}
