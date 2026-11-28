package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTrashRejectsReplacedFileDirectoryAndSymlink(t *testing.T) {
	for _, replacement := range []string{"file", "directory", "symlink"} {
		t.Run(replacement, func(t *testing.T) {
			root := t.TempDir()
			entry := writeFixture(t, root, "original", "data")
			if err := os.Rename(entry.path, entry.path+".saved"); err != nil {
				t.Fatal(err)
			}
			switch replacement {
			case "file":
				writeFixture(t, root, "original", "replacement")
			case "directory":
				if err := os.Mkdir(entry.path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(entry.path+".saved", entry.path); err != nil {
					t.Fatal(err)
				}
			}
			result := moveToTrash([]fileEntry{entry})
			if len(result.removed) != 0 || len(result.failures) != 1 {
				t.Fatalf("must reject changed file: %+v", result)
			}
			if _, err := os.Lstat(entry.path); err != nil {
				t.Fatalf("replacement must remain: %v", err)
			}
		})
	}
}

func TestTrashSkipsMissingFile(t *testing.T) {
	entry := writeFixture(t, t.TempDir(), "gone", "data")
	if err := os.Remove(entry.path); err != nil {
		t.Fatal(err)
	}
	result := moveToTrash([]fileEntry{entry})
	if len(result.removed) != 0 || len(result.failures) != 0 || len(result.missing) != 1 || result.missing[0] != entry.path || len(result.items) != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestTrashValidationUsesCurrentFileSize(t *testing.T) {
	entry := writeFixture(t, t.TempDir(), "growing.log", "old")
	if err := os.WriteFile(entry.path, []byte("a larger file after scanning"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := validateForMove(entry)
	if err != nil || info.Size() != 28 || entry.size != 3 {
		t.Fatalf("validation must read the latest size: info=%v err=%v", info, err)
	}
}

func TestNativePreviewPathsAreLiteralJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quoted ' $(touch nope) `touch nope` 中文\n.txt")
	p := helperPreviewController(t)
	id := p.request()
	started := p.apply(id, path)
	if started.err != nil || started.process == nil {
		t.Fatalf("preview did not start: %+v", started)
	}
	event := waitPreviewReady(t, started.process, id)
	if event.Path != path {
		t.Fatalf("path changed during IPC: %q", event.Path)
	}
	p.Close()
	waitPreview(t, started.process)
}
