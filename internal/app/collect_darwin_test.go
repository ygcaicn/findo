//go:build darwin && cgo

package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestCollectMovesTemporaryFilesWithoutOverwriting(t *testing.T) {
	root := t.TempDir()
	a := writeFixture(t, root, "input-a/report.txt", "first")
	b := writeFixture(t, root, "input-b/report.txt", "second")
	existing := writeFixture(t, root, "collection/report.txt", "existing")
	if err := os.Mkdir(filepath.Join(root, "collection", "report (1).txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	result := collectFiles([]fileEntry{a, b}, filepath.Dir(existing.path), time.Now())
	if len(result.moved) != 2 || len(result.failures) != 0 || len(result.missing) != 0 {
		t.Fatalf("collection failed: %+v", result)
	}
	for index, file := range []fileEntry{a, b} {
		if _, err := os.Lstat(file.path); !os.IsNotExist(err) {
			t.Fatal("collected file must leave its original location")
		}
		data, err := os.ReadFile(result.moved[index].destination)
		want := []string{"first", "second"}[index]
		if err != nil || string(data) != want {
			t.Fatalf("moved content changed: %q %v", data, err)
		}
	}
	if filepath.Base(result.moved[0].destination) != "report (2).txt" || filepath.Base(result.moved[1].destination) != "report (3).txt" {
		t.Fatal("existing file and directory names must be skipped")
	}
	data, _ := os.ReadFile(existing.path)
	if string(data) != "existing" {
		t.Fatal("collection overwrote the existing file")
	}
	late := writeFixture(t, root, "input-c/report.txt", "late")
	if err := systemMoveFile(late.path, existing.path); !errors.Is(err, os.ErrExist) {
		t.Fatalf("native move must reject a name taken after preflight: %v", err)
	}
	if _, err := os.Stat(late.path); err != nil {
		t.Fatal("a failed move must preserve its source")
	}
}

func TestCollectDefaultReusesStartupDirectoryAcrossBatches(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	a := writeFixture(t, home, "input/.env", "first")
	b := writeFixture(t, home, "other/.env", "second")
	startedAt := time.Date(2026, 11, 28, 23, 59, 59, 0, time.Local)
	first := collectFiles([]fileEntry{a}, "", startedAt)
	second := collectFiles([]fileEntry{b}, first.destination, startedAt.Add(24*time.Hour))
	want := filepath.Join(home, "Desktop", "collect_20261128.235959")
	if first.destination != want || second.destination != want || len(first.moved) != 1 || len(second.moved) != 1 {
		t.Fatalf("batches must share the launch timestamp directory: %+v %+v", first, second)
	}
	if filepath.Base(second.moved[0].destination) != ".env (1)" {
		t.Fatal("collision handling must also preserve extensionless dotfiles")
	}
}

func TestCollectCommandMovesHiddenSelectionsAndPreviewFollows(t *testing.T) {
	m := fixtureModel(t)
	m.collectPath = t.TempDir()
	a, b, remaining := m.files[0], m.files[1], m.files[2]
	m.selected[a.path], m.selected[b.path] = true, true
	m.query = "tiny"
	m.rebuildVisible("")
	m = press(m, runes("p"))
	m.previewProcess = &previewProcess{}
	next, cmd := m.Update(runes("c"))
	m = next.(model)
	if cmd == nil || !m.collecting {
		t.Fatal("c must schedule the selected files")
	}
	batch := cmd().(tea.BatchMsg)
	result := batch[0]().(collectResult)
	if len(result.moved) != 2 || len(result.failures) != 0 {
		t.Fatalf("hidden selections were not collected: %+v", result)
	}
	next, _ = m.Update(result)
	m = next.(model)
	if len(m.files) != 1 || m.files[0].path != remaining.path || len(m.selected) != 0 || !m.previewOpen || m.previewPath != remaining.path {
		t.Fatal("collection must prune hidden selections and preserve the remaining preview")
	}
	if m.collectedCount != 2 || m.trashedCount != 0 {
		t.Fatal("collection and Trash must have separate totals")
	}
}

func TestCollectFailureKeepsSourceAndCanContinue(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses source-directory permissions")
	}
	root := t.TempDir()
	blocked := writeFixture(t, root, "readonly/blocked.txt", "keep")
	good := writeFixture(t, root, "input/good.txt", "move")
	if err := os.Chmod(filepath.Dir(blocked.path), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(blocked.path), 0o755) })
	result := collectFiles([]fileEntry{blocked, good}, filepath.Join(root, "collection"), time.Now())
	if len(result.failures) != 1 || len(result.moved) != 1 || result.moved[0].source != good.path {
		t.Fatalf("one failed move must not prevent later files from moving: %+v", result)
	}
	data, err := os.ReadFile(blocked.path)
	if err != nil || string(data) != "keep" {
		t.Fatal("a failed move must retain the original file")
	}
	empty := filepath.Join(root, "empty-collection")
	failed := collectFiles([]fileEntry{blocked}, empty, time.Now())
	if len(failed.failures) != 1 || len(failed.moved) != 0 {
		t.Fatalf("expected the move to fail: %+v", failed)
	}
	if _, err := os.Stat(empty); !os.IsNotExist(err) {
		t.Fatal("no successful moves must leave no newly created empty collection directory")
	}
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	collectFiles([]fileEntry{blocked}, empty, time.Now())
	if _, err := os.Stat(empty); err != nil {
		t.Fatal("a preexisting collection directory must be preserved")
	}
}
