//go:build darwin && cgo

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func firstOperationMessage(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected an operation command")
	}
	for {
		message := cmd()
		batch, ok := message.(tea.BatchMsg)
		if !ok {
			return message
		}
		if len(batch) == 0 {
			t.Fatal("empty operation batch")
		}
		cmd = batch[0]
	}
}

func TestCollectUndoRestoresOriginalWithoutOverwritingAndUpdatesSummary(t *testing.T) {
	m := fixtureModel(t)
	m.collectPath = t.TempDir()
	source := m.files[0]
	existing := writeFixture(t, m.collectPath, source.name, "existing collection item")
	m = press(m, runes("p"))
	m.previewProcess = &previewProcess{}
	next, cmd := m.Update(runes("c"))
	m = next.(model)
	collected := firstOperationMessage(t, cmd).(collectResult)
	next, _ = m.Update(collected)
	m = next.(model)
	if len(m.undoSteps) != 1 || m.undoSteps[0][0].kind != collectMove || m.collectedCount != 1 {
		t.Fatal("collection must create one shared undo step")
	}
	if err := os.WriteFile(source.path, []byte("replacement at original path"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, cmd = sendPreviewKey(m, "u")
	blocked := firstOperationMessage(t, cmd).(restoreResult)
	next, _ = m.Update(blocked)
	m = next.(model)
	if len(blocked.failures) != 1 || m.collectedCount != 1 || len(m.undoSteps) != 1 {
		t.Fatal("a conflict must preserve collection totals and remain retryable")
	}
	if data, err := os.ReadFile(source.path); err != nil || string(data) != "replacement at original path" {
		t.Fatal("undo overwrote the new original-path file")
	}
	if err := os.Remove(source.path); err != nil {
		t.Fatal(err)
	}
	m, cmd = sendPreviewKey(m, "u")
	restored := firstOperationMessage(t, cmd).(restoreResult)
	next, _ = m.Update(restored)
	m = next.(model)
	if len(restored.items) != 1 || len(restored.failures) != 0 || len(m.files) != 3 || m.previewPath != source.path {
		t.Fatal("retry must restore the original file and preview focus")
	}
	if m.collectedCount != 0 || m.collectedBytes != 0 || len(m.collectedFiles) != 0 || m.trashedCount != 0 || len(m.undoSteps) != 0 {
		t.Fatal("collection undo must update its own totals and active file log")
	}
	if strings.Contains(m.cleanupSummary(), "本次收集") {
		t.Fatal("a fully undone collection must not print a collection summary")
	}
	if data, err := os.ReadFile(source.path); err != nil || string(data) != "12345" {
		t.Fatal("undo did not restore the collected contents")
	}
	if _, err := os.Lstat(collected.moved[0].destination); !os.IsNotExist(err) {
		t.Fatal("undo must move the collected item back out of the collection directory")
	}
	if data, err := os.ReadFile(existing.path); err != nil || string(data) != "existing collection item" {
		t.Fatal("undo must preserve preexisting collection items")
	}
}

func TestCollectDirectoryUndoPreservesProjectLabelsAndContents(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "project/pyproject.toml", "project")
	writeFixture(t, root, "project/.venv/pyvenv.cfg", "config")
	writeFixture(t, root, "project/.venv/lib/package.py", "code")
	opts, _, err := parseOptions([]string{root, "-q", "rule:venv", "-c", filepath.Join(root, "collection")}, os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	next, _ := m.Update(m.scanCommand()())
	m = next.(model)
	if len(m.files) != 1 {
		t.Fatal("expected one virtual environment")
	}
	original := m.files[0]
	next, cmd := m.Update(runes("c"))
	m = next.(model)
	result := firstOperationMessage(t, cmd).(collectResult)
	next, _ = m.Update(result)
	m = next.(model)
	if len(m.files) != 0 || m.collectedCount != 1 || len(m.undoSteps) != 1 {
		t.Fatal("the whole virtual environment must be collected in one step")
	}
	next, cmd = m.Update(runes("u"))
	m = next.(model)
	restored := firstOperationMessage(t, cmd).(restoreResult)
	next, _ = m.Update(restored)
	m = next.(model)
	if len(restored.failures) != 0 || len(m.files) != 1 || !m.files[0].isDirectory() || m.files[0].label != original.label || m.files[0].project != original.project || m.collectedCount != 0 {
		t.Fatalf("directory undo must restore contents, labels, and statistics: %+v", restored)
	}
	if data, err := os.ReadFile(filepath.Join(original.path, "lib/package.py")); err != nil || string(data) != "code" {
		t.Fatal("directory contents did not return to the original project")
	}
}
