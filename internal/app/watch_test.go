package app

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestWatchScopesIncludeMissingSourcesAndGlobPrefixes(t *testing.T) {
	home, _, _ := queryFixture(t)
	opts, _ := scanQueryOptions(t, "-q", "rule:wework")
	scopes := liveWatchScopes(opts)
	if !slices.Contains(scopes, filepath.Join(home, "Library/Containers/com.tencent.WeWorkMac/Data/Documents/Profiles")) {
		t.Fatalf("glob source prefix missing: %v", scopes)
	}
	for _, test := range []struct{ pattern, prefix string }{
		{"~/cache/*/media", filepath.Join(home, "cache")},
		{"/tmp/nonexistent/cache", "/tmp/nonexistent/cache"},
		{"/tmp/account[12]/cache", "/tmp"},
		{`/tmp/literal\[name\]/cache`, "/tmp/literal[name]/cache"},
	} {
		if got := watchPatternPrefix(test.pattern, home); got != test.prefix {
			t.Errorf("prefix(%q)=%q, want %q", test.pattern, got, test.prefix)
		}
	}
}

func TestWatchChangesAreBoundedAndIncludeMarkerDependencies(t *testing.T) {
	changes := fileChanges{Paths: []string{"/project/package.json", "/project/package.json"}}
	changes.merge(fileChanges{Paths: []string{"/project/cache/file"}})
	if len(changes.Paths) != 2 || !watchPathRelevant("/project/package.json", "/project/node_modules", 0x11000, []string{"package.json"}) || watchPathRelevant("/project/package.json", "/elsewhere", 0x11000, []string{"package.json"}) {
		t.Fatalf("unexpected invalidation: %+v", changes)
	}
	changes.merge(fileChanges{Paths: make([]string, 8193)})
	if !changes.Rescan || len(changes.Paths) != 0 {
		t.Fatal("overflow must request a full refresh")
	}
}

func TestWatchIgnoresUnrelatedSiblingAndAncestorMetadata(t *testing.T) {
	if watchPathRelevant("/home/user/.zsh_history", "/home/user/Program", 0x11000, []string{"package.json"}) {
		t.Fatal("unrelated home-directory writes must not refresh Program")
	}
	if watchPathRelevant("/home/user", "/home/user/Program", watchIsDir|0x400, nil) {
		t.Fatal("parent metadata alone must not refresh an unchanged root")
	}
	if !watchPathRelevant("/home/user/Program/file.txt", "/home/user/Program", 0x11000, nil) || !watchPathRelevant("/home/user", "/home/user/Program", watchIsDir|watchRemoved, nil) {
		t.Fatal("real changes or root ancestor removal were filtered out")
	}
}

func TestWatchCollectionExclusionPreservesExplicitRoot(t *testing.T) {
	root := t.TempDir()
	collect := filepath.Join(root, "collect")
	if !watchExcludesCollectionTree(options{root: root, collectPath: collect}) {
		t.Fatal("nested collection tree should be ignored")
	}
	if watchExcludesCollectionTree(options{root: collect, collectPath: collect}) {
		t.Fatal("explicit collection root must retain events for nested entries")
	}
}
