package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func recursiveAppsFixture(t *testing.T) (options, scanResult) {
	t.Helper()
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	fixturePrefix := "findo-tree-" + filepath.Base(root) + "-"
	for _, path := range []string{"a1.app/Contents/Frameworks/a.so", "a1.app/Contents/b.SO", "a1.app/Other/keep.so", "a1/Contents/not-app.so", "a1-contents/other.so", "a1.app2/Contents/not-app.so", "a1-other.app/Contents/c.so"} {
		path = filepath.Join(filepath.Dir(path), fixturePrefix+filepath.Base(path))
		writeFixture(t, root, path, "fixture")
	}
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  applications:
    roots: {paths: [%q]}
    rules:
      app:
        query: "maxdepth:10 type:d path:*.app"
        aggregate: {id: "{entry.path}", name: "{entry.name}"}
        rules:
          contents:
            query: "maxdepth:10 type:d path:*.app/*Contents"
            aggregate: {id: "{entry.path}", name: "{entry.name}"}
            rules:
              so:
                query: "maxdepth:10 type:f path:*.app/*Contents/* iname:*.so"
`, root))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:applications")
	return opts, result
}
func TestRecursiveQueriesAreIndependentAndORed(t *testing.T) {
	opts, result := recursiveAppsFixture(t)
	if opts.plan.tree == nil {
		t.Fatal("tree program missing")
	}
	if len(result.files) != 7 {
		for _, file := range result.files {
			t.Log(file.path, file.treeMatches)
		}
		t.Fatalf("expected 2 app anchors, 2 Contents anchors and 3 files; got %d", len(result.files))
	}
	counts := map[string]int{}
	for _, file := range result.files {
		for _, match := range file.treeMatches {
			counts[match.Node]++
		}
		if strings.HasSuffix(file.path, "keep.so") || strings.Contains(file.path, "not-app.so") {
			t.Fatal("query omitted full path constraint", file.path)
		}
	}
	if counts["applications.app"] != 2 || counts["applications.app.contents"] != 2 || counts["applications.app.contents.so"] != 3 {
		t.Fatal(counts)
	}
}
func TestAggregateIdentityHasNoPrefixOrSeparatorAliases(t *testing.T) {
	seen := map[string]bool{}
	for _, parts := range [][4]string{{"", "app", "root", "a1.app"}, {"", "app", "root", "a1"}, {"", "app", "root", "a1-contents"}, {"a", "b/c", "d", "e"}, {"a/b", "c", "d", "e"}, {"a", "app", "root-2", "a1.app"}, {"b", "app", "root", "a1.app"}} {
		key := aggregateIdentity(parts[0], parts[1], parts[2], parts[3])
		if seen[key] {
			t.Fatal("aggregate identity collision", parts)
		}
		seen[key] = true
	}
}
func TestRecursiveNodeCaptureAndSingleRootContext(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "Chrome1/Default/a.tmp", "a")
	writeFixture(t, root, "Chrome2/Profile 1/b.tmp", "bb")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  chrome:
    roots: {paths: [%q]}
    aggregate: {id: "{root.path}", name: "{root.name}"}
    capture: {from: entry.relative_path, regex: '^(?P<profile>[^/]+)/'}
    rules:
      files:
        query: "type:f name:*.tmp"
        aggregate: {id: "{capture.profile}", name: "{capture.profile}"}
`, filepath.Join(root, "Chrome*")))
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:chrome")
	if len(result.files) != 2 {
		t.Fatal(result)
	}
	for _, file := range result.files {
		if len(file.treeMatches) != 1 || file.treeMatches[0].Values["capture.profile"] == "" {
			t.Fatal(file)
		}
		if !strings.HasPrefix(filepath.Base(file.treeMatches[0].Root), "Chrome") {
			t.Fatal("root context was lost", file.treeMatches)
		}
	}
}
func TestRecursiveRefsAndCycles(t *testing.T) {
	store := ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "a.tmp", "a")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  files:
    roots: {paths: [%q]}
    query: "type:f name:*.tmp"
  caches:
    aggregate: {id: caches, name: 缓存}
    rules:
      mounted: {ref: files}
`, root))
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:caches")
	if len(result.files) != 1 {
		t.Fatal(result)
	}
	cycle := configFixture(t, root, "cycle.yaml", "version: 1\nrules:\n  a:\n    rules:\n      b: {ref: a}\n")
	if _, err := loadConfiguration([]string{cycle}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatal("ref cycle accepted", err)
	}
	if err := store.runCommand(context.Background(), []string{"list", "--rules-file", config}, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestRecursiveNodeReferenceUsesOwnQuery(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "folder/a.tmp", "a")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  inventory:
    roots: {paths: [%q]}
    rules:
      directories:
        query: "type:d name:folder"
        rules:
          files: {query: "type:f name:*.tmp"}
      impossible:
        query: "type:f rule:inventory.directories"
`, root))
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:inventory")
	for _, file := range result.files {
		if file.hasTreeMatch("inventory.impossible") {
			t.Fatal("node reference included its descendants instead of its own directory predicate", file.path)
		}
	}
}

func TestRecursiveQueryResolverSelectsAndEnriches(t *testing.T) {
	_ = ruleStoreFixture(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "data")
	writeFixture(t, root, "a.tmp", "a")
	for _, include := range []bool{true, false} {
		spec := resolverHelper(t, "raw", fmt.Sprintf(`{"include":%t,"values":{"label":"Native metadata"}}`, include))
		document := configDocument{Version: 1, Rules: map[string]appPreset{"cache": {Roots: &rootSpec{Paths: []string{root}}, Query: "type:f name:*.tmp", Resolver: &spec, Aggregate: &aggregateSpec{ID: "{root.path}", Name: "{meta.label}"}}}}
		data, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		config := configFixture(t, home, "select.json", string(data))
		opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:cache")
		if !include {
			if len(result.files) != 0 {
				t.Fatal("selector refusal ignored", result)
			}
			continue
		}
		if len(result.files) != 1 || result.files[0].treeMatches[0].Values["label"] != "Native metadata" {
			t.Fatal(result)
		}
		store := indexedTreeFixture(t, opts, result)
		navigator := loadTreeNavigator(t, store.tree, "")
		file, ok := navigator.row(0)
		if !ok || file.name != "Native metadata" {
			t.Fatal(file)
		}
	}
}

func TestNestedRemoteTreeExecutablesNeedDoubleConsent(t *testing.T) {
	store := ruleStoreFixture(t)
	roots := resolverHelper(t, "fixture")
	selector := resolverHelper(t, "raw", `{"include":true}`)
	document := configDocument{Version: 1, Rules: map[string]appPreset{"cache": {Children: map[string]appPreset{"items": {Roots: &rootSpec{Resolver: &roots, Paths: []string{"*"}}, Query: "type:f", Resolver: &selector}}}}}
	config, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(rulePack{SchemaVersion: 1, ID: "remote", Version: "1.0.0", MinFindoVersion: "0.10.0", UpdateURL: "https://fixture.invalid/source", Config: config})
	if err != nil {
		t.Fatal(err)
	}
	output, err := seedExecutableRulePack(t, store, data, "y\nn\n")
	if err == nil || strings.Count(output, "[y/N]") != 2 || !strings.Contains(output, "cache.items@remote roots") || !strings.Contains(output, "cache.items@remote select") {
		t.Fatal("nested executable not disclosed", err, output)
	}
	if _, err := seedExecutableRulePack(t, store, data, "y\ny\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfiguration(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store.root, "objects", "roots.calls")); !os.IsNotExist(err) {
		t.Fatal("install or configuration loading executed nested resolver", err)
	}
}

func TestRecursiveParentUsesItsOwnResolverMetadata(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "a.tmp", "a")
	selector := resolverHelper(t, "raw", `{"include":true,"values":{"label":"parent-name"}}`)
	document := configDocument{Version: 1, Rules: map[string]appPreset{"cache": {Roots: &rootSpec{Paths: []string{root}}, Query: "type:f name:*.tmp", Resolver: &selector, Aggregate: &aggregateSpec{ID: "{meta.label}", Name: "{meta.label}"}, Children: map[string]appPreset{"files": {Query: "type:f name:*.tmp"}}}}}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	config := configFixture(t, root, "rules.json", string(data))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:cache")
	store := indexedTreeFixture(t, opts, result)
	navigator := loadTreeNavigator(t, store.tree, "")
	file, ok := navigator.row(0)
	if !ok || file.groupKey == "" || file.name != "parent-name" {
		t.Fatal("parent metadata was replaced with child metadata", file)
	}
}

func TestRecursiveRefMountsLegacyCompositeAndViewOverride(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "a.tmp", "a")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  legacy-base:
    sources:
      - roots: {paths: [%q]}
        select: {files: "name:*.tmp"}
  legacy-combined:
    query: "rule:legacy-base"
  caches:
    aggregate: {id: caches, name: 缓存}
    rules:
      imported:
        ref: legacy-combined
        aggregate: {id: imported, name: 已有规则}
`, root))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:caches")
	if opts.plan.tree == nil || len(result.files) != 1 || !result.files[0].hasTreeMatch("caches.imported") {
		t.Fatal("legacy composition was flattened out of its mount", result)
	}
	store := indexedTreeFixture(t, opts, result)
	top := loadTreeNavigator(t, store.tree, "")
	parent, ok := top.row(0)
	if !ok || parent.name != "缓存" {
		t.Fatal(parent)
	}
	children := loadTreeNavigator(t, store.tree, parent.groupKey)
	mounted, ok := children.row(0)
	if !ok || mounted.name != "已有规则" || mounted.covered != 1 {
		t.Fatal(mounted)
	}
}

func TestRecursiveIndexModesPreserveMatches(t *testing.T) {
	for _, flag := range []string{"--index-root", "--index"} {
		t.Run(flag, func(t *testing.T) {
			opts, _ := recursiveAppsFixture(t)
			config := opts.configFiles[len(opts.configFiles)-1]
			path := filepath.Join(t.TempDir(), "tree.fo")
			indexed, session := openTestIndex(t, "--rules-file", config, "-q", "rule:applications", flag+"="+path)
			first := indexed.plan.scan(context.Background())
			if first.err != nil || len(first.files) != 7 {
				t.Fatal("indexed scan lost structural matches", len(first.files), first.err)
			}
			for _, file := range first.files {
				if len(file.treeMatches) == 0 {
					t.Fatal("index omitted node metadata", file.path)
				}
			}
			if err := session.Close(); err != nil {
				t.Fatal(err)
			}
			reloaded, _ := openTestIndex(t, "--rules-file", config, "-q", "rule:applications", flag+"="+path)
			second := reloaded.plan.scan(context.Background())
			if second.err != nil || len(second.files) != 7 {
				t.Fatal("index reload lost matches", len(second.files), second.err)
			}
			store := indexedTreeFixture(t, reloaded, second)
			count, _, err := store.tree.groupStats(context.Background(), "")
			if err != nil || count != 3 {
				t.Fatal("index reload lost target membership", count, err)
			}
		})
	}
}
