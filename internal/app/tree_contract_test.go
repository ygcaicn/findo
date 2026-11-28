package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestTreeClassifierBindsExactNodeAndSuppliesQueryLabels(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "Chrome/Default/hit.tmp", "hit")
	writeFixture(t, root, "Chrome/shallow.tmp", "shallow")
	writeFixture(t, root, "Chrome/Default/deep/miss.tmp", "deep")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  chrome-cache:
    roots: {paths: [%q]}
    aggregate: {id: "{root.path}", name: "{root.name}"}
    rules:
      profiles:
        query: "mindepth:2 maxdepth:2 type:f name:*.tmp"
      selected:
        query: "type:f label:cleanable"
classifiers:
  chrome-cache-profile:
    when: "rule:chrome-cache.profiles"
    category: cache.browser
    labels: [cleanable, rebuildable]
`, filepath.Join(root, "Chrome")))
	for _, mode := range []string{"direct", "--index-root", "--index"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"--rules-file", config, "-q", "rule:chrome-cache label:cleanable"}
			var opts options
			var result scanResult
			if mode == "direct" {
				opts, result = scanQueryOptions(t, args...)
			} else {
				args = append(args, mode+"="+filepath.Join(t.TempDir(), "tree.fo"))
				opts, _ = openTestIndex(t, args...)
				result = opts.plan.scan(context.Background())
			}
			if result.err != nil || len(result.files) != 1 {
				t.Fatalf("%d entries: %v", len(result.files), result.err)
			}
			file := result.files[0]
			if file.name != "hit.tmp" || !file.hasTreeMatch("chrome-cache.selected") || !containsString(file.presentation.labels, "cache.browser") {
				t.Fatal(file)
			}
			store := indexedTreeFixture(t, opts, result)
			filter, err := parseListSearchWithRules("label:cleanable", opts.plan.catalog)
			if err != nil {
				t.Fatal(err)
			}
			navigator := &treeNavigator{index: store.tree}
			if err := navigator.load(context.Background(), filter, nil); err != nil || len(navigator.refs) != 1 {
				t.Fatal("tree label filter lost group", err)
			}
		})
	}
}

func TestTreeClassifierRespectsSelectorExclusion(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "hit.tmp", "hit")
	selector := resolverHelper(t, "raw", `{"include":false}`)
	document := configDocument{Version: 1, Rules: map[string]appPreset{
		"tree": {Roots: &rootSpec{Paths: []string{root}}, Children: map[string]appPreset{
			"all":      {Query: "type:f name:*.tmp"},
			"rejected": {Query: "type:f name:*.tmp", Resolver: &selector},
		}},
	}, Classifiers: map[string]classifierSpec{"rejected": {When: "rule:tree.rejected", Labels: badgeValues("cleanable")}}}
	data, _ := json.Marshal(document)
	config := configFixture(t, root, "rules.yaml", string(data))
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:tree")
	if len(result.files) != 1 || containsString(result.files[0].presentation.labels, "cleanable") {
		t.Fatal("classifier bypassed select resolver", result)
	}
}

func TestRootPruneAcrossTraversalModes(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "a.app/Contents/a.so", "outer")
	writeFixture(t, root, "a.app/Contents/nested.app/Contents/b.so", "nested")
	for _, directories := range []bool{false, true} {
		query := "type:f iname:*.so"
		if directories {
			query += " or type:d path:*.app"
		}
		config := configFixture(t, root, fmt.Sprintf("rules-%t.yaml", directories), fmt.Sprintf(`version: 1
rules:
  applications:
    roots:
      paths: [%q]
      prune: "type:d path:*.app/*.app"
    query: %q
`, root, query))
		for _, mode := range []string{"direct", "--index-root", "--index"} {
			t.Run(fmt.Sprintf("%t/%s", directories, mode), func(t *testing.T) {
				args := []string{"--rules-file", config, "-q", "rule:applications"}
				var result scanResult
				if mode == "direct" {
					_, result = scanQueryOptions(t, args...)
				} else {
					args = append(args, mode+"="+filepath.Join(t.TempDir(), "prune.fo"))
					opts, _ := openTestIndex(t, args...)
					result = opts.plan.scan(context.Background())
				}
				if result.err != nil {
					t.Fatal(result.err)
				}
				want := 1
				if directories {
					want = 3
				}
				if len(result.files) != want {
					t.Fatalf("got %d entries, want %d: %+v", len(result.files), want, result.files)
				}
				for _, file := range result.files {
					if file.name == "b.so" {
						t.Fatal("descended into pruned directory")
					}
				}
			})
		}
	}
	for _, invalid := range []string{"rule:doc", "label:cleanable", "size:+1M", "bare-substring"} {
		if _, err := parseRootPrune(invalid); err == nil {
			t.Fatal("unsupported traversal predicate accepted", invalid)
		}
	}
}

func TestLocalizedTreeNamesRoundTripAndIdentity(t *testing.T) {
	previous := language()
	t.Cleanup(func() { languageState.Store(previous) })
	data := []byte(`{"id":"{root.path}","name":{"zh-CN":"缓存","en":"Cache"}}`)
	var aggregate aggregateSpec
	var display displaySpec
	languageState.Store("zh-CN")
	if err := json.Unmarshal(data, &aggregate); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"name":{"zh-CN":"{entry.name} 缓存","en":"{entry.name} cache"},"tip":{"en":"Details"}}`), &display); err != nil {
		t.Fatal(err)
	}
	encodedAggregate, _ := json.Marshal(aggregate)
	encodedDisplay, _ := json.Marshal(display)
	languageState.Store("en")
	if err := json.Unmarshal(encodedAggregate, &aggregate); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encodedDisplay, &display); err != nil {
		t.Fatal(err)
	}
	if aggregate.name() != "Cache" || *display.localized().Name != "{entry.name} cache" || aggregate.ID != "{root.path}" {
		t.Fatal(aggregate, display)
	}
	inherited := mergeClassifier(classifierSpec{Display: display}, classifierSpec{Display: displaySpec{Tip: textValue("new tip")}})
	if *inherited.Display.localized().Name != "{entry.name} cache" {
		t.Fatal("merge lost name translations")
	}
	languageState.Store("zh-CN")
	if *inherited.Display.localized().Name != "{entry.name} 缓存" || *inherited.Display.localized().Tip != "new tip" {
		t.Fatal("override/translation merge failed")
	}
	var invalid displaySpec
	_ = json.Unmarshal([]byte(`{"name":{"zh-CN":"有效","en":"{unknown}"}}`), &invalid)
	if err := validateRecursiveRule(appPreset{ID: "invalid", Display: invalid}); err == nil {
		t.Fatal("noncurrent language template was not validated")
	}
}

func TestTreePreviewDirectoryAndLogicalSnapshot(t *testing.T) {
	opts, result := recursiveAppsFixture(t)
	store := indexedTreeFixture(t, opts, result)
	navigator := loadTreeNavigator(t, store.tree, "")
	file, _ := navigator.row(0)
	if !strings.HasSuffix(file.groupPreviewPath, ".app") {
		t.Fatal("directory anchor lacks actual preview path", file)
	}
	p := helperPreviewController(t)
	m := model{opts: opts, rows: store, tree: navigator, preview: p}
	next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	m = next.(model)
	if m.treeRequest != nil || !m.previewOpen || m.previewPath != file.groupPreviewPath || m.previewEntry != file.path || cmd == nil {
		t.Fatal("p must preview directory without entering", m.previewPath)
	}
	started := cmd().(previewStarted)
	if started.err != nil {
		t.Fatal(started.err)
	}
	waitPreviewReady(t, started.process, m.previewID)
	m.previewProcess = started.process
	next, _ = m.updatePreview(previewEvent{ID: m.previewID, Type: "select", Path: m.previewPath, process: started.process})
	m = next.(model)
	if !m.selectionWorking || m.selectionRequest != nil {
		t.Fatal("native preview did not start group selection")
	}
	// Completing navigation to a directory subgroup must update its preview.
	contents := loadTreeNavigator(t, store.tree, file.groupKey)
	m.viewGeneration = 1
	msg := treeViewMsg{generation: 1, store: store, navigator: contents}
	next, _ = m.Update(msg)
	m = next.(model)
	child, _ := contents.row(0)
	if m.previewEntry != child.path || m.previewPath != child.groupPreviewPath {
		t.Fatal("preview did not follow group navigation", m.previewPath)
	}
	m.tree, m.cursor = navigator, 0

	// A logical group may have a source-root location hint, but still must
	// preview its selected members rather than that source directory.
	if _, err := store.work.Exec(`UPDATE tree_groups SET preview_path='' WHERE key=?`, file.groupKey); err != nil {
		t.Fatal(err)
	}
	clear(navigator.cache)
	m.previewOpen = false
	next, cmd = m.togglePreview()
	m = next.(model)
	if m.treeRequest != nil || m.previewPath == file.groupPreviewPath || filepath.Ext(m.previewPath) != ".txt" {
		t.Fatal("logical group used root as directory preview", m.previewPath)
	}
	data, err := os.ReadFile(m.previewPath)
	if err != nil || !strings.Contains(string(data), "Contents") {
		t.Fatal(string(data), err)
	}
	if m.syncPreview() != nil {
		t.Fatal("logical preview was reopened for same focus")
	}
	started = cmd().(previewStarted)
	if started.err != nil {
		t.Fatal(started.err)
	}
	waitPreviewReady(t, started.process, m.previewID)
	path := m.previewPath
	p.Close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("snapshot artifact not cleaned", err)
	}
}

func TestTreeUnknownSizesPreserveLowerBoundAndLatestModified(t *testing.T) {
	opts, result := recursiveAppsFixture(t)
	latest := time.Unix(1730000000, 123)
	unknown := false
	for i := range result.files {
		if result.files[i].isDirectory() {
			continue
		}
		result.files[i].modified = latest
		if !unknown {
			result.files[i].size = -1
			unknown = true
		}
	}
	store := indexedTreeFixture(t, opts, result)
	stats, err := store.tree.groupDetails(context.Background(), "")
	if err != nil || !stats.Partial || stats.Size != 14 || !stats.Modified.Equal(latest) {
		t.Fatal(stats, err)
	}
	navigator := loadTreeNavigator(t, store.tree, "")
	if !navigator.partial {
		t.Fatal("summary lost incomplete size flag")
	}
	partial := false
	for i := range navigator.refs {
		file, _ := navigator.row(i)
		partial = partial || file.sizePartial
		if !file.modified.Equal(latest) {
			t.Fatal("group date is not latest member", file)
		}
		if file.sizePartial && !strings.HasSuffix(file.sizeText(), "+") {
			t.Fatal("unknown size presented as complete", file.sizeText())
		}
	}
	if !partial {
		t.Fatal("group lost partial flag")
	}
}

func TestPruneDoesNotTagMembersDiscoveredByAnotherSource(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "outer.app/nested.app/b.so", "nested")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  applications:
    roots: {paths: [%q], prune: "type:d path:*.app/*.app"}
    rules:
      pruned: {query: "type:f iname:*.so"}
      explicit:
        roots: {paths: [%q]}
        query: "type:f iname:*.so"
`, root, filepath.Join(root, "outer.app/nested.app")))
	for _, indexed := range []bool{false, true} {
		var result scanResult
		if indexed {
			opts, _ := openTestIndex(t, "--rules-file", config, "-q", "rule:applications", "--index-root="+filepath.Join(t.TempDir(), "tree.fo"))
			result = opts.plan.scan(context.Background())
		} else {
			_, result = scanQueryOptions(t, "--rules-file", config, "-q", "rule:applications")
		}
		if result.err != nil || len(result.files) != 1 {
			t.Fatal(result)
		}
		file := result.files[0]
		if file.hasTreeMatch("applications.pruned") || !file.hasTreeMatch("applications.explicit") {
			t.Fatal("prune leaked across source contexts", file.treeMatches)
		}
	}
}

func TestTreeEmptySourcesAndAnchors(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	for _, source := range []string{filepath.Join(root, "missing"), filepath.Join(root, "no-match-*")} {
		config := configFixture(t, root, "empty.yaml", fmt.Sprintf(`version: 1
rules:
  empty:
    roots: {paths: [%q]}
    query: "type:f"
    aggregate: {id: all, name: Empty}
`, source))
		opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:empty")
		if result.err != nil || len(result.files) != 0 {
			t.Fatal(result)
		}
		store := indexedTreeFixture(t, opts, result)
		if len(loadTreeNavigator(t, store.tree, "").refs) != 0 {
			t.Fatal("empty source generated a placeholder")
		}
	}
	config := configFixture(t, root, "anchor.yaml", fmt.Sprintf(`version: 1
rules:
  anchor:
    roots: {paths: [%q]}
    query: "type:d maxdepth:0"
    aggregate: {id: "{entry.path}", name: "{entry.name}"}
    rules:
      absent: {query: "type:f name:*.missing"}
`, root))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:anchor")
	store := indexedTreeFixture(t, opts, result)
	navigator := loadTreeNavigator(t, store.tree, "")
	file, ok := navigator.row(0)
	if !ok || file.covered != 0 || file.size != 0 || file.groupPreviewPath != result.files[0].path {
		t.Fatal("empty directory anchor lost its directory preview", file)
	}
}
