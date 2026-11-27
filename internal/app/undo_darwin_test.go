//go:build darwin && cgo

package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeUndoIntegration(t *testing.T) {
	if os.Getenv("FILECLEAN_TEST_TRASH") != "1" {
		t.Skip("set FILECLEAN_TEST_TRASH=1 to test Trash and undo with temporary fixtures")
	}
	root := t.TempDir()
	a := writeFixture(t, root, "fileclean undo 中文 ' $\n.txt", "restore original data")
	b := writeFixture(t, root, "nested/second.txt", "restore nested file")
	deleted := moveToTrash([]fileEntry{a, b})
	if len(deleted.failures) > 0 || len(deleted.items) != 2 {
		t.Fatalf("native Trash did not return two restore records: %+v", deleted)
	}
	if err := os.Remove(filepath.Dir(b.path)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.path, []byte("conflict"), 0o600); err != nil {
		t.Fatal(err)
	}
	partial := restoreFiles(deleted.items)
	if len(partial.items) != 1 || len(partial.failures) != 1 {
		t.Fatalf("expected one restore and one conflict: %+v", partial)
	}
	data, _ := os.ReadFile(a.path)
	if string(data) != "conflict" {
		t.Fatal("restore overwrote a conflict")
	}
	if err := os.Remove(a.path); err != nil {
		t.Fatal(err)
	}
	retry := restoreFiles([]trashedFile{partial.failures[0].item})
	if len(retry.items) != 1 || len(retry.failures) != 0 {
		t.Fatalf("retry failed: %+v", retry)
	}
	for _, file := range []fileEntry{a, b} {
		data, err := os.ReadFile(file.path)
		if err != nil || int64(len(data)) != file.size {
			t.Fatalf("restored file is incorrect: %v", err)
		}
	}
}
