//go:build darwin && cgo

package app

import (
	"os"
	"testing"
)

func TestDecodePartialTrashResult(t *testing.T) {
	result := decodeTrashResult([]string{"/ok", "/failed"}, []byte(`[{"ok":true},{"ok":false,"error":"denied"}]`))
	if len(result.removed) != 1 || result.removed[0] != "/ok" || len(result.failures) != 1 || result.failures[0].path != "/failed" {
		t.Fatalf("unexpected result: %+v", result)
	}
	for _, output := range []string{"invalid", "[]", "null"} {
		result := decodeTrashResult([]string{"/ok"}, []byte(output))
		if len(result.removed) != 0 || len(result.failures) != 1 {
			t.Fatalf("invalid result must fail safely: %+v", result)
		}
	}
}

// Opt-in integration test: only files created by this test go to the real Trash.
func TestNativeTrashIntegration(t *testing.T) {
	if os.Getenv("FILECLEAN_TEST_TRASH") != "1" {
		t.Skip("set FILECLEAN_TEST_TRASH=1 to test the macOS Trash with temporary files")
	}
	root := t.TempDir()
	files := []fileEntry{
		writeFixture(t, root, "fileclean-test 空格 ' \" $ ` ;\n.txt", "temporary fixture"),
		writeFixture(t, root, "nested/fileclean-test.txt", "temporary fixture"),
	}
	result := moveToTrash(files)
	if len(result.removed) != 2 || len(result.failures) != 0 {
		t.Fatalf("native Trash failed: %+v", result)
	}
	for _, file := range files {
		if _, err := os.Lstat(file.path); !os.IsNotExist(err) {
			t.Errorf("file should have left its original location: %v", err)
		}
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("parent directory must remain: %v", err)
	}
}
