package app

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
	"time"
)

// A Chrome-shaped hierarchy with overlapping age groups. Entry metadata lives
// in SQLite; constructing the benchmark never touches a browser's cache.
func largeTreeFixture(tb testing.TB, count int) *treeIndex {
	tb.Helper()
	ctx := context.Background()
	store, err := openSQLiteList()
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { store.Close() })
	root := &ruleTreeNode{ID: "chrome", Spec: appPreset{Roots: &rootSpec{}, Aggregate: &aggregateSpec{ID: "{root.path}", Name: "{root.name}"}}}
	temporary := &ruleTreeNode{ID: "chrome.temporary", Parent: root, Spec: appPreset{Aggregate: &aggregateSpec{ID: "temporary", Name: "Temporary files"}}}
	seven := &ruleTreeNode{ID: "chrome.temporary.seven", Parent: temporary, OwnID: "seven", Spec: appPreset{Aggregate: &aggregateSpec{ID: "seven", Name: "Older than seven days"}}}
	fourteen := &ruleTreeNode{ID: "chrome.temporary.fourteen", Parent: temporary, OwnID: "fourteen", Spec: appPreset{Aggregate: &aggregateSpec{ID: "fourteen", Name: "Older than fourteen days"}}}
	root.Children, temporary.Children = []*ruleTreeNode{temporary}, []*ruleTreeNode{seven, fourteen}
	program := &treeProgram{Nodes: map[string]*ruleTreeNode{root.ID: root, temporary.ID: temporary, seven.ID: seven, fourteen.ID: fourteen}}
	writer, err := store.writer(ctx)
	if err != nil {
		tb.Fatal(err)
	}
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("cache-%08d", i)
		info := &indexedFileInfo{name: name, mode: 0600, size: 128, modified: time.Unix(1700000000, 0)}
		file := fileEntry{path: filepath.Join("/cache/Chrome/Default/Cache/Cache_Data", name), name: name, info: info, size: 128, modified: info.modified, treeReady: true,
			treeMatches: []treeMatch{{Node: seven.ID, Root: "/cache/Chrome"}}}
		if i%2 == 0 {
			file.treeMatches = append(file.treeMatches, treeMatch{Node: fourteen.ID, Root: "/cache/Chrome"})
		}
		writer.append(file)
	}
	if err := writer.finish(ctx); err != nil {
		tb.Fatal(err)
	}
	if err := buildTreeIndex(ctx, store, program); err != nil {
		tb.Fatal(err)
	}
	return store.tree
}

func BenchmarkTreeNavigation(b *testing.B) {
	index := largeTreeFixture(b, 3000)
	ctx := context.Background()
	root := &treeNavigator{index: index}
	if err := root.load(ctx, listSearch{}, nil); err != nil {
		b.Fatal(err)
	}
	first, ok := root.row(0)
	if !ok {
		b.Fatal("missing root group")
	}
	for _, item := range []struct{ name, key string }{{"root", ""}, {"browser", first.groupKey}} {
		b.Run(item.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				navigator := &treeNavigator{index: index, key: item.key}
				if err := navigator.load(ctx, listSearch{}, nil); err != nil {
					b.Fatal(err)
				}
				for rank := 0; rank < min(30, len(navigator.refs)); rank++ {
					if _, ok := navigator.row(rank); !ok {
						b.Fatal("missing row")
					}
				}
			}
		})
	}
}

func TestTreeStatisticsDirectoryCoverageInPathOrder(t *testing.T) {
	index := largeTreeFixture(t, 0)
	ctx := context.Background()
	items := []struct {
		path      string
		size      int64
		directory bool
	}{
		{"a", 100, true}, {"a/file", 10, false}, {"a/unknown", -1, false},
		{"a-", 6, false}, {"a-1", 20, true}, {"a-1/file", 2, false}, {"a10", 4, false},
		{"b", -1, true}, {"b/file", 7, false}, {"b/sub", 30, true}, {"b/sub/file", 12, false},
	}
	writer, err := index.store.writer(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		mode := fs.FileMode(0600)
		if item.directory {
			mode |= fs.ModeDir
		}
		file := fileEntry{path: filepath.Join("/cache/Chrome", item.path), name: filepath.Base(item.path), size: item.size,
			info: &indexedFileInfo{name: filepath.Base(item.path), mode: mode, size: item.size}, treeReady: true,
			treeMatches: []treeMatch{{Node: "chrome.temporary.seven", Root: "/cache/Chrome"}}}
		writer.append(file)
	}
	if err := writer.finish(ctx); err != nil {
		t.Fatal(err)
	}
	if err := buildTreeIndex(ctx, index.store, index.program); err != nil {
		t.Fatal(err)
	}
	stats, err := index.groupDetails(ctx, "")
	if err != nil || stats.Count != len(items) || stats.Size != 167 || !stats.Partial {
		t.Fatal("directory coverage/unknown lower bound incorrect", stats, err)
	}
	// A known whole-root directory covers all of the unknown/known children.
	file := fileEntry{path: "/cache/Chrome", name: "Chrome", size: 512, info: &indexedFileInfo{name: "Chrome", mode: fs.ModeDir, size: 512}, treeReady: true,
		treeMatches: []treeMatch{{Node: "chrome.temporary.seven", Root: "/cache/Chrome"}}}
	if _, err := index.store.restore(ctx, file); err != nil {
		t.Fatal(err)
	}
	if err := buildTreeIndex(ctx, index.store, index.program); err != nil {
		t.Fatal(err)
	}
	stats, err = index.groupDetails(ctx, "")
	if err != nil || stats.Count != len(items)+1 || stats.Size != 512 || stats.Partial {
		t.Fatal("known root did not cover descendants", stats, err)
	}
}
