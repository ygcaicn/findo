package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func indexedTreeFixture(t *testing.T, opts options, result scanResult) *sqliteList {
	t.Helper()
	store, err := openSQLiteList()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	writer, err := store.writer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range result.files {
		writer.append(file)
	}
	if err := writer.finish(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := store.collapseDirectories(context.Background()); err != nil {
		t.Fatal(err)
	}
	store.revealCovered = true
	if err := buildTreeIndex(context.Background(), store, opts.plan.tree); err != nil {
		t.Fatal(err)
	}
	return store
}
func loadTreeNavigator(t *testing.T, index *treeIndex, key string) *treeNavigator {
	t.Helper()
	navigator := &treeNavigator{index: index, key: key}
	if err := navigator.load(context.Background(), listSearch{}, nil); err != nil {
		t.Fatal(err)
	}
	return navigator
}
func TestTreeDirectoryAnchorsAreSeparatedByExactPaths(t *testing.T) {
	opts, result := recursiveAppsFixture(t)
	store := indexedTreeFixture(t, opts, result)
	root := loadTreeNavigator(t, store.tree, "")
	if len(root.refs) != 2 {
		t.Fatal("unexpected app groups", len(root.refs))
	}
	for rank := range root.refs {
		app, ok := root.row(rank)
		if !ok || app.groupKey == "" {
			t.Fatal(app)
		}
		if app.name != "a1.app" && app.name != "a1-other.app" {
			t.Fatal("prefix-only app leaked into groups", app.name)
		}
		contents := loadTreeNavigator(t, store.tree, app.groupKey)
		if len(contents.refs) != 1 {
			t.Fatal("Contents mixed across applications", app.name, len(contents.refs))
		}
		folder, ok := contents.row(0)
		if !ok || folder.name != "Contents" {
			t.Fatal(folder)
		}
		leaf := loadTreeNavigator(t, store.tree, folder.groupKey)
		expected := 1
		if app.name == "a1.app" {
			expected = 2
		}
		if len(leaf.refs) != expected {
			t.Fatal("wrong app membership", app.name, len(leaf.refs))
		}
		for rank := range leaf.refs {
			file, ok := leaf.row(rank)
			if !ok || file.groupKey != "" || !strings.Contains(file.path, string(filepath.Separator)+app.name+string(filepath.Separator)) {
				t.Fatal("entry crossed app boundary", app.name, file)
			}
		}
	}
	count, size, err := store.tree.groupStats(context.Background(), "")
	if err != nil || count != 3 || size != 21 {
		t.Fatal("directory anchors counted as targets", count, size, err)
	}
}
func TestTreeNavigationRestoresParentAndGroupSelection(t *testing.T) {
	opts, result := recursiveAppsFixture(t)
	store := indexedTreeFixture(t, opts, result)
	m := newModel(opts)
	defer m.cancelScan()
	defer m.preview.Close()
	m.scanning = false
	m.rows = store
	m.tree = loadTreeNavigator(t, store.tree, "")
	m.cursor = 1
	m.query = ""
	m.sort = nameAscending
	app, ok := m.focusedFile()
	if !ok {
		t.Fatal("missing focused group")
	}
	m.toggleFocusedSelection()
	command := m.startSelection()
	if command == nil {
		t.Fatal("group selection not queued")
	}
	selected := command().(selectionResult)
	if selected.err != nil {
		t.Fatal(selected.err)
	}
	m.rowSelection = selected.selected
	m.selectionWorking = false
	expected := 1
	if app.name == "a1.app" {
		expected = 2
	}
	if m.selectionCount() != expected {
		t.Fatal("selected anchor instead of members", m.selectionCount())
	}
	next, _ := m.handleKey(runes("l"))
	m = next.(model)
	if m.treeRequest == nil || m.treeRequest.key != app.groupKey || m.selectionCount() != expected {
		t.Fatal("l must enter without changing selection")
	}
	command = m.startPagedView()
	if command == nil {
		t.Fatal("navigation did not request view")
	}
	message := command().(treeViewMsg)
	m.acceptTreeView(message)
	if m.tree.key != app.groupKey || len(m.tree.stack) != 1 {
		t.Fatal("wrong navigation state", m.tree.key)
	}
	next, _ = m.handleKey(runes("h"))
	m = next.(model)
	if m.treeRequest == nil || m.treeRequest.key != "" || m.selectionCount() != expected {
		t.Fatal("h must return without changing selection")
	}
	message = m.startPagedView()().(treeViewMsg)
	m.acceptTreeView(message)
	if m.tree.key != "" || m.cursor != 1 || m.sort != nameAscending {
		t.Fatal("parent position was not restored", m.cursor, m.sort)
	}
	if strings.Contains(m.View(), "\x00group") {
		t.Fatal("internal group ID shown as path")
	}
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRight})
	if next.(model).treeRequest == nil {
		t.Fatal("right arrow did not enter the focused group")
	}
}
func TestTreeCrossRootOrchestrationAndRepeatedLocalIDs(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "Chrome1/Default/a.tmp", "a")
	writeFixture(t, root, "Chrome2/Default/b.tmp", "bb")
	writeFixture(t, root, "Telegram/c.tmp", "ccc")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  chrome:
    roots: {paths: [%q]}
    query: "type:f name:*.tmp"
    aggregate: {id: "{root.path}", name: "{root.name}"}
  telegram:
    roots: {paths: [%q]}
    query: "type:f name:*.tmp"
    aggregate: {id: "{root.path}", name: Telegram}
  caches:
    aggregate: {id: caches, name: 缓存}
    rules:
      chrome: {ref: chrome}
      telegram: {ref: telegram}
`, filepath.Join(root, "Chrome*"), filepath.Join(root, "Telegram")))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:caches")
	store := indexedTreeFixture(t, opts, result)
	top := loadTreeNavigator(t, store.tree, "")
	if len(top.refs) != 1 {
		t.Fatal("cross-root parent did not aggregate", len(top.refs))
	}
	parent, ok := top.row(0)
	if !ok || parent.name != "缓存" {
		t.Fatal(parent)
	}
	children := loadTreeNavigator(t, store.tree, parent.groupKey)
	if len(children.refs) != 3 {
		t.Fatal("sources merged by display prefix", len(children.refs))
	}
	names := map[string]int64{}
	for rank := range children.refs {
		file, ok := children.row(rank)
		if !ok {
			t.Fatal(rank)
		}
		names[file.name] = file.size
	}
	if names["Chrome1"] != 1 || names["Chrome2"] != 2 || names["Telegram"] != 3 {
		t.Fatal(names)
	}
}
func TestTreeMixedLeafDirectoriesCoverSelectedChildren(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "cache-dir/sub/a.tmp", "a")
	writeFixture(t, root, "cache-file.tmp", "bb")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  cache:
    roots: {paths: [%q]}
    query: "mindepth:1 (type:f or type:d) match:*/cache-*"
    aggregate: {id: cache, name: 缓存}
`, root))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:cache")
	store := indexedTreeFixture(t, opts, result)
	count, size, err := store.tree.groupStats(context.Background(), "")
	if err != nil || count != 4 || size != 3 {
		t.Fatal("overlapping targets counted twice", count, size, err)
	}
	selected := &rowSelection{}
	if err := store.tree.members(context.Background(), "", func(id uint32, _ int64) bool { selected.set(id, true); return true }); err != nil {
		t.Fatal(err)
	}
	childPath := filepath.Join(root, "cache-dir/sub/a.tmp")
	childPath, err = filepath.EvalSymlinks(childPath)
	if err != nil {
		t.Fatal(err)
	}
	if !selectedParentDirectory(store, selected, childPath) {
		t.Fatal("selected directory did not cover child")
	}
	standalone, err := filepath.EvalSymlinks(filepath.Join(root, "cache-file.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if selectedParentDirectory(store, selected, standalone) {
		t.Fatal("unrelated directory treated as parent")
	}
}

func TestTreeDeepNavigationDoesNotUseRuleReferenceDepth(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	dataRoot := filepath.Join(root, "data")
	writeFixture(t, dataRoot, "a.tmp", "a")
	const depth = 140
	node := appPreset{Query: "type:f name:*.tmp", Aggregate: &aggregateSpec{ID: "leaf", Name: "leaf"}}
	for i := depth - 2; i >= 0; i-- {
		node = appPreset{Query: "type:f name:*.tmp", Aggregate: &aggregateSpec{ID: fmt.Sprintf("level-%d", i), Name: fmt.Sprintf("level-%d", i)}, Children: map[string]appPreset{"next": node}}
	}
	node.Roots = &rootSpec{Paths: []string{dataRoot}}
	document := configDocument{Version: 1, Rules: map[string]appPreset{"deep": node}}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	config := configFixture(t, root, "deep.json", string(data))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:deep")
	if len(result.files) != 1 {
		t.Fatal(result)
	}
	tasks, err := opts.plan.resolve()
	if err != nil || len(tasks) != 1 {
		t.Fatal("independent nodes did not share one root scan", len(tasks), err)
	}
	store := indexedTreeFixture(t, opts, result)
	key := ""
	for i := 0; i < depth; i++ {
		navigator := loadTreeNavigator(t, store.tree, key)
		if len(navigator.refs) != 1 {
			t.Fatal(i, len(navigator.refs))
		}
		row, ok := navigator.row(0)
		if !ok || row.groupKey == "" {
			t.Fatal("tree stopped at a fixed depth", i, row)
		}
		key = row.groupKey
	}
	leaf := loadTreeNavigator(t, store.tree, key)
	file, ok := leaf.row(0)
	if !ok || file.groupKey != "" || file.name != "a.tmp" {
		t.Fatal("deep leaf missing", file)
	}
}

func TestTreeImplicitInputRootsDoNotShareLocalAggregateIDs(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	a, b := filepath.Join(root, "a1"), filepath.Join(root, "a1-contents")
	writeFixture(t, a, "same.tmp", "a")
	writeFixture(t, b, "same.tmp", "bb")
	config := configFixture(t, root, "rules.yaml", `version: 1
rules:
  files:
    query: "type:f name:*.tmp"
    aggregate: {id: "{entry.name}", name: "{entry.name}"}
`)
	opts, result := scanQueryOptions(t, a, b, "--rules-file", config, "-q", "rule:files")
	store := indexedTreeFixture(t, opts, result)
	navigator := loadTreeNavigator(t, store.tree, "")
	if len(navigator.refs) != 2 {
		t.Fatal("different input roots shared a group", len(navigator.refs))
	}
	first, _ := navigator.row(0)
	second, _ := navigator.row(1)
	if first.groupKey == second.groupKey || first.size+second.size != 3 {
		t.Fatal("source identity missing from aggregate key", first, second)
	}
}

func TestTreeMissingCaptureRemainsIndividual(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "a.tmp", "a")
	writeFixture(t, root, "b.tmp", "bb")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  cache:
    roots: {paths: [%q]}
    query: "type:f name:*.tmp"
    capture: {from: entry.name, regex: '^missing-(?P<id>.*)$'}
    aggregate: {id: "{capture.id}", name: unknown}
`, root))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:cache")
	store := indexedTreeFixture(t, opts, result)
	navigator := loadTreeNavigator(t, store.tree, "")
	if len(navigator.refs) != 2 {
		t.Fatal("unidentified entries merged", len(navigator.refs))
	}
	for rank := range navigator.refs {
		file, ok := navigator.row(rank)
		if !ok || file.groupKey != "" || file.presentation.tip == "" {
			t.Fatal("unidentified entry was hidden or grouped", file)
		}
	}
}
