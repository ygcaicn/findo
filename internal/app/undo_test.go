package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUndoHistoryLimitAndOrder(t *testing.T) {
	m := fixtureModel(t)
	for i := 0; i < 105; i++ {
		m.pushUndo([]movedFile{{path: fmt.Sprint(i)}})
	}
	if len(m.undoSteps) != 100 || m.undoSteps[0][0].path != "5" || m.undoSteps[99][0].path != "104" {
		t.Fatal("only the newest 100 deletion operations should remain")
	}
	next, cmd := m.undoLastMove()
	m = next.(model)
	if cmd == nil || !m.restoring || len(m.undoSteps) != 99 || m.undoSteps[98][0].path != "103" {
		t.Fatal("undo must take the most recent operation first")
	}
}

func TestUndoPartialRestoreRetryAndNetTotals(t *testing.T) {
	m := fixtureModel(t)
	a, b := m.files[0], m.files[1]
	items := []movedFile{{path: a.path, size: a.size}, {path: b.path, size: b.size}}
	m.applyTrashResult(trashResult{removed: []string{a.path, b.path}, items: items})
	if len(m.undoSteps) != 1 || m.trashedCount != 2 {
		t.Fatal("a batch deletion is one undo step")
	}
	next, _ := m.undoLastMove()
	m = next.(model)
	m.applyRestoreResult(restoreResult{restored: []fileEntry{a}, items: items[:1], failures: []restoreFailure{{items[1], errors.New("conflict")}}})
	if m.restoring || len(m.files) != 2 || m.trashedCount != 1 || m.trashedBytes != b.size || len(m.undoSteps) != 1 || m.undoSteps[0][0].path != b.path {
		t.Fatal("successful restores must reduce totals; failed items must remain retryable")
	}
	next, _ = m.undoLastMove()
	m = next.(model)
	m.applyRestoreResult(restoreResult{restored: []fileEntry{b}, items: items[1:]})
	if len(m.files) != 3 || m.trashedCount != 0 || m.trashedBytes != 0 || len(m.undoSteps) != 0 || !strings.Contains(m.cleanupSummary(), "合计 0 B") {
		t.Fatal("restoring the rest must return the list and net cleanup totals to their original state")
	}
}

func TestRestoreRefusesConflictAndReplacedTrashItem(t *testing.T) {
	root := t.TempDir()
	file := writeFixture(t, root, "trash/original.txt", "original data")
	item := movedFile{path: filepath.Join(root, "destination", "original.txt"), storedPath: file.path, size: file.size, info: file.info}
	writeFixture(t, root, "destination/original.txt", "new file must remain")
	result := restoreFiles([]movedFile{item})
	if len(result.items) != 0 || len(result.failures) != 1 {
		t.Fatal("same-name files must never be overwritten")
	}
	data, _ := os.ReadFile(item.path)
	if string(data) != "new file must remain" {
		t.Fatal("conflict file changed")
	}
	if err := os.Remove(item.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file.path, file.path+".saved"); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "trash/original.txt", "replacement")
	if err := validateForRestore(item); err == nil {
		t.Fatal("a replacement at the Trash path must not be restored")
	}
}

func TestUndoRespectsBusyAndScanState(t *testing.T) {
	m := fixtureModel(t)
	m.pushUndo([]movedFile{{path: "pending"}})
	m.scanning = true
	m = press(m, runes("u"))
	if m.restoring || len(m.undoSteps) != 1 {
		t.Fatal("undo should wait for scanning")
	}
	m.scanning = false
	m = press(m, runes("u"))
	if !m.restoring {
		t.Fatal("u must start restoring")
	}
	if _, quit := m.Update(runes("q")); quit != nil {
		t.Fatal("quit must wait for restore completion")
	}
}

func TestPreviewCanUndoAndFocusTheRestoredFile(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	process := &previewProcess{}
	m.previewProcess = process
	file := m.files[0]
	item := movedFile{path: file.path, size: file.size}
	next, _ := m.Update(trashResult{removed: []string{file.path}, items: []movedFile{item}})
	m = next.(model)
	m, cmd := sendPreviewKey(m, "u")
	if !m.restoring || cmd == nil {
		t.Fatal("u in the native preview must start restoring")
	}
	next, _ = m.Update(restoreResult{restored: []fileEntry{file}, items: []movedFile{item}})
	m = next.(model)
	if !m.previewOpen || m.previewPath != file.path || m.focusedPath() != file.path || m.trashedCount != 0 {
		t.Fatal("restoring from preview must update focus, preview, and net totals")
	}
}

func TestCollectAndTrashShareUndoOrderAndSeparateNetTotals(t *testing.T) {
	m := fixtureModel(t)
	a, b := m.files[0], m.files[1]
	collectItem := movedFile{path: a.path, storedPath: "/collection/a", size: a.size, info: a.info, entry: a, kind: collectMove}
	m.applyCollectResult(collectResult{moved: []collectedFile{{source: a.path, destination: collectItem.storedPath, size: a.size}}, items: []movedFile{collectItem}})
	trashItem := movedFile{path: b.path, storedPath: "/trash/b", size: b.size, info: b.info, entry: b, kind: trashMove}
	m.applyTrashResult(trashResult{removed: []string{b.path}, items: []movedFile{trashItem}})
	if len(m.undoSteps) != 2 || m.undoSteps[1][0].kind != trashMove || m.undoSteps[0][0].kind != collectMove {
		t.Fatal("both operation kinds must share a chronological undo stack")
	}
	next, _ := m.undoLastMove()
	m = next.(model)
	m.applyRestoreResult(restoreResult{restored: []fileEntry{b}, items: []movedFile{trashItem}})
	if m.trashedCount != 0 || m.collectedCount != 1 || m.collectedBytes != a.size {
		t.Fatal("undoing Trash must preserve active collection totals")
	}
	next, _ = m.undoLastMove()
	m = next.(model)
	m.applyRestoreResult(restoreResult{restored: []fileEntry{a}, items: []movedFile{collectItem}})
	if m.collectedCount != 0 || m.collectedBytes != 0 || len(m.collectedFiles) != 0 || m.trashedCount != 0 || len(m.undoSteps) != 0 {
		t.Fatal("undoing collection must clear only its own net totals and log")
	}
}
