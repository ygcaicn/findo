//go:build darwin && cgo

package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestDirectoryCollectionKeepsContentsAndProjectIdentification(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	for _, project := range []string{"alpha", "beta"} {
		writeFixture(t, root, project+"/package.json", "{}")
		writeFixture(t, root, project+"/node_modules/module/code.js", "12345")
	}
	writeFixture(t, root, "alpha/node_modules/module/node_modules/nested/cache", "12")
	outside := writeFixture(t, t.TempDir(), "outside.txt", "external source")
	if err := os.Symlink(outside.path, filepath.Join(root, "alpha/node_modules/external")); err != nil {
		t.Fatal(err)
	}
	collection := filepath.Join(root, "collection")
	existing := writeFixture(t, collection, "node_modules/keep.txt", "existing data")
	opts, _, err := parseOptions([]string{root, "-q", "rule:node_modules", "-c", collection}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	scanned := m.scanCommand()().(scanResult)
	if len(scanned.files) != 2 || scanned.bytes != 12 {
		t.Fatalf("collection directory must be excluded: %+v", scanned)
	}
	next, _ := m.Update(scanned)
	m = next.(model)
	m = press(m, runes("a"))
	writeFixture(t, root, "alpha/node_modules/new-file", "123")
	next, cmd := m.Update(runes("c"))
	m = next.(model)
	result := cmd().(tea.BatchMsg)[0]().(collectResult)
	if len(result.moved) != 2 || len(result.failures) != 0 {
		t.Fatalf("whole directory collection failed: %+v", result)
	}
	next, _ = m.Update(result)
	m = next.(model)
	if len(m.files) != 0 || m.collectedCount != 2 || m.collectedBytes != 15 || m.trashedCount != 0 {
		t.Fatal("directory collection must use current recursive sizes and independent item counts")
	}
	for _, file := range result.moved {
		if !file.directory {
			t.Fatal("directory move must retain its entry type")
		}
		if data, err := os.ReadFile(filepath.Join(file.destination, "module/code.js")); err != nil || string(data) != "12345" {
			t.Fatal("moving a directory must preserve its nested contents")
		}
		if _, err := os.Lstat(file.source); !os.IsNotExist(err) {
			t.Fatal("the directory must leave its original location")
		}
		if strings.Contains(file.source, "alpha") {
			if target, err := os.Readlink(filepath.Join(file.destination, "external")); err != nil || target != outside.path {
				t.Fatal("directory collection must preserve symlinks without traversing them")
			}
		}
	}
	if data, err := os.ReadFile(existing.path); err != nil || string(data) != "existing data" {
		t.Fatal("an existing same-named directory must not be overwritten")
	}
	if data, err := os.ReadFile(outside.path); err != nil || string(data) != "external source" {
		t.Fatal("symlink targets outside the collected directory must stay untouched")
	}
	refreshed := m.scanCommand()().(scanResult)
	if refreshed.err != nil || len(refreshed.files) != 0 {
		t.Fatalf("refresh must not rediscover nested caches in the collection directory: %+v", refreshed)
	}
	summary := m.cleanupSummary()
	if !strings.Contains(summary, "alpha/node_modules/") || !strings.Contains(summary, "beta/node_modules/") || !strings.Contains(summary, "本次收集：2 项，合计 15 B") {
		t.Fatalf("collection output must distinguish source projects: %s", summary)
	}
}

func TestNativeDirectoryTrashUndoIntegration(t *testing.T) {
	if os.Getenv("FINDO_TEST_TRASH") != "1" {
		t.Skip("set FINDO_TEST_TRASH=1 to move and restore a test-created cache directory")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "project/package.json", "{}")
	writeFixture(t, root, "project/node_modules/lib/a.js", "12345")
	entry, err := directoryEntry(context.Background(), filepath.Join(root, "project/node_modules"), scanTarget{
		root: root, rule: appRule{Scope: "project", Name: "node_modules", ProjectMarkers: []string{"package.json"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	deleted := moveToTrash([]fileEntry{entry})
	if len(deleted.removed) != 1 || len(deleted.items) != 1 || len(deleted.failures) != 0 || deleted.sizes[entry.path] != 5 {
		t.Fatalf("directory Trash move failed: %+v", deleted)
	}
	if err := os.Mkdir(entry.path, 0o755); err != nil {
		t.Fatal(err)
	}
	if blocked := restoreFiles(deleted.items); len(blocked.failures) != 1 || len(blocked.items) != 0 {
		t.Fatal("directory undo must refuse a replacement directory at the original path")
	}
	if err := os.Remove(entry.path); err != nil {
		t.Fatal(err)
	}
	restored := restoreFiles(deleted.items)
	if len(restored.restored) != 1 || len(restored.failures) != 0 || !restored.restored[0].isDirectory() || restored.restored[0].label != entry.label || restored.restored[0].project != entry.project {
		t.Fatalf("undo must restore the directory and its project context: %+v", restored)
	}
	if data, err := os.ReadFile(filepath.Join(entry.path, "lib/a.js")); err != nil || string(data) != "12345" {
		t.Fatal("undo lost the directory contents")
	}
	m := newModel(options{root: root})
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	m.files = []fileEntry{entry}
	m.rebuildVisible("")
	m.applyTrashResult(deleted)
	if m.trashedCount != 1 || m.trashedDirectories != 1 || m.trashedBytes != 5 {
		t.Fatal("directory cleanup totals must count one item and recursive bytes")
	}
	m.applyRestoreResult(restored)
	if m.trashedCount != 0 || m.trashedDirectories != 0 || m.trashedBytes != 0 || len(m.files) != 1 {
		t.Fatal("directory undo must restore the list and net totals")
	}
}
