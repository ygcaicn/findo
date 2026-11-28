//go:build darwin && cgo

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func treeOperationModel(t *testing.T, opts options, result scanResult) model {
	t.Helper()
	store := indexedTreeFixture(t, opts, result)
	m := newModel(opts)
	m.scanning = false
	m.rows = store
	m.tree = loadTreeNavigator(t, store.tree, "")
	ids, err := store.orderedIDs(context.Background(), sizeDescending, listSearch{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.rowOrder = newRowOrder(ids)
	for rank := range m.tree.refs {
		file, ok := m.tree.row(rank)
		if ok && file.name == "a1.app" {
			m.cursor = rank
			return m
		}
	}
	t.Fatal("app group missing")
	return m
}
func finishTreeOperationView(t *testing.T, m *model) {
	t.Helper()
	m.viewRequest = true
	command := m.startPagedView()
	if command == nil {
		t.Fatal("tree view not refreshed after file operation")
	}
	message := command().(treeViewMsg)
	m.acceptTreeView(message)
	if message.err != nil {
		t.Fatal(message.err)
	}
}
func TestTreeGroupCollectionAndUndoMovesOnlyLeaves(t *testing.T) {
	opts, result := recursiveAppsFixture(t)
	m := treeOperationModel(t, opts, result)
	defer m.cancelScan()
	defer m.preview.Close()
	defer m.closeUndoJournals()
	defer func() {
		if m.viewCancel != nil {
			m.viewCancel()
		}
	}()
	m.collectPath = filepath.Join(t.TempDir(), "collected")
	app, _ := m.focusedFile()
	runRowOperation(t, &m, m.beginRowOperation(collectMove, nil))
	if m.collectedCount != 2 || len(m.undoSteps) != 1 {
		t.Fatal("group did not create one leaf-only operation", m.collectedCount, len(m.undoSteps), m.status)
	}
	for _, file := range result.files {
		if strings.Contains(file.path, "/a1.app/") && file.isDirectory() {
			if _, err := os.Stat(file.path); err != nil {
				t.Fatal("directory anchor was moved", file.path, err)
			}
		}
	}
	finishTreeOperationView(t, &m)
	count, _, err := m.rows.tree.groupStats(context.Background(), app.groupKey)
	if err != nil || count != 0 {
		t.Fatal("group statistics did not follow moved leaves", count, err)
	}
	next, command := m.undoLastMove()
	m = next.(model)
	runRowOperation(t, &m, command)
	if m.collectedCount != 0 || len(m.undoSteps) != 0 {
		t.Fatal("group undo did not restore one operation", m.status)
	}
	finishTreeOperationView(t, &m)
	count, _, err = m.rows.tree.groupStats(context.Background(), app.groupKey)
	if err != nil || count != 2 {
		t.Fatal("restored leaves did not rejoin the original group", count, err)
	}
}
func TestTreeAncestorHookBlocksGroupMembers(t *testing.T) {
	opts, _ := recursiveAppsFixture(t)
	config := opts.configFiles[len(opts.configFiles)-1]
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	hook := hookHelper(t, "deny")
	root := document["rules"].(map[string]any)["applications"].(map[string]any)
	root["hooks"] = map[string]any{"before_trash": map[string]any{"command": hook.Command}}
	data, err = yaml.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:applications")
	m := treeOperationModel(t, opts, result)
	defer m.cancelScan()
	defer m.preview.Close()
	defer m.closeUndoJournals()
	defer func() {
		if m.viewCancel != nil {
			m.viewCancel()
		}
	}()
	runRowOperation(t, &m, m.beginRowOperation(trashMove, nil))
	if m.trashedCount != 0 || len(m.undoSteps) != 0 || !m.statusErr || !strings.Contains(m.status, "app is running") {
		t.Fatal("ancestor hook was not applied to grouped leaf targets", m.trashedCount, m.status)
	}
	for _, file := range result.files {
		if _, err := os.Stat(file.path); err != nil {
			t.Fatal("denied group member was moved", file.path, err)
		}
	}
}
func TestTreeGroupNativeTrashAndUndo(t *testing.T) {
	if os.Getenv("FINDO_TEST_TRASH") != "1" {
		t.Skip("set FINDO_TEST_TRASH=1; only test-created files are moved")
	}
	opts, result := recursiveAppsFixture(t)
	m := treeOperationModel(t, opts, result)
	defer m.cancelScan()
	defer m.preview.Close()
	defer m.closeUndoJournals()
	defer func() {
		if m.viewCancel != nil {
			m.viewCancel()
		}
	}()
	runRowOperation(t, &m, m.beginRowOperation(trashMove, nil))
	if m.trashedCount != 2 || len(m.undoSteps) != 1 {
		t.Fatal("aggregate Trash action failed", m.trashedCount, m.status)
	}
	next, command := m.undoLastMove()
	m = next.(model)
	runRowOperation(t, &m, command)
	if m.trashedCount != 0 || len(m.undoSteps) != 0 {
		t.Fatal("aggregate Trash undo failed", m.status)
	}
	for _, file := range result.files {
		if _, err := os.Stat(file.path); err != nil {
			t.Fatal("native undo lost an entry", file.path, err)
		}
	}
}

func TestNativeRestoreNeedsSearchButNotDirectoryReadPermission(t *testing.T) {
	root := t.TempDir()
	file := writeFixture(t, root, "source/known.txt", "restore without listing source")
	item := movedFile{path: filepath.Join(root, "destination/known.txt"), storedPath: file.path, size: file.size, info: file.info, entry: file}
	if err := os.Chmod(filepath.Dir(file.path), 0300); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(file.path), 0700)
	result := restoreFiles([]movedFile{item})
	if len(result.items) != 1 || len(result.failures) != 0 {
		t.Fatalf("known-source restore required source directory enumeration: %+v", result)
	}
	data, err := os.ReadFile(item.path)
	if err != nil || string(data) != "restore without listing source" {
		t.Fatal(string(data), err)
	}
}
