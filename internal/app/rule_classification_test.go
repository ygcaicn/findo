package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func inlineRuleFixture(t *testing.T, extra string) string {
	t.Helper()
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "Chrome1/Default/a.tmp", "a")
	writeFixture(t, root, "Chrome2/Profile/b.tmp", "bb")
	writeFixture(t, root, "Chrome1/shallow.tmp", "keep")
	return configFixture(t, root, "inline.yaml", fmt.Sprintf(`version: 1
namespace: inline-demo
rules:
  cache:
    roots: {paths: [%q]}
    capture: {from: root.name, regex: '^(?P<browser>Chrome.*)$'}
    priority: 200
    category: cache.browser
    labels: [cleanable, rebuildable]
    aggregate: {id: "{root.path}", name: "{root.name}"}
    display:
      icon: "🧭"
      badges: [rebuildable]
      name: "{capture.browser}:{entry.name}"
      fallback: "{root.name}"
      secondary: "{root.name}"
      tip: "Browser cache"
    rules:
      files:
        query: "mindepth:2 maxdepth:2 type:f name:*.tmp"
%s`, filepath.Join(root, "Chrome*"), extra))
}

func TestInlineRuleClassificationAndScopedDisplaySurviveIndexes(t *testing.T) {
	config := inlineRuleFixture(t, "")
	for _, mode := range []string{"direct", "--index-root", "--index"} {
		t.Run(mode, func(t *testing.T) {
			args := []string{"--rules-file", config, "-q", "rule:cache@inline-demo label:cleanable"}
			var opts options
			var result scanResult
			if mode == "direct" {
				opts, result = scanQueryOptions(t, args...)
			} else {
				args = append(args, mode+"="+filepath.Join(t.TempDir(), "inline.fo"))
				var session *indexSession
				opts, session = openTestIndex(t, args...)
				result = opts.plan.scan(context.Background())
				if result.err != nil {
					t.Fatal(result.err)
				}
				if err := session.Close(); err != nil {
					t.Fatal(err)
				}
				opts, _ = openTestIndex(t, args...)
				result = opts.plan.scan(context.Background())
			}
			if result.err != nil || len(result.files) != 2 {
				t.Fatalf("%d results: %v", len(result.files), result.err)
			}
			store := indexedTreeFixture(t, opts, result)
			for _, original := range result.files {
				id, err := store.idForPath(context.Background(), original.path)
				if err != nil {
					t.Fatal(err)
				}
				file, err := store.get(context.Background(), id)
				if err != nil {
					t.Fatal(err)
				}
				renderEntryPresentation(&file)
				browser := filepath.Base(filepath.Dir(filepath.Dir(file.path)))
				view := file.presentation
				if view.icon != "🧭" || view.name != browser+":"+file.name || view.secondary != browser || view.tip != "Browser cache" || view.category != "cache.browser" || !containsString(view.badges, "rebuildable") || !containsString(view.labels, "cleanable") {
					t.Fatal("inline properties or template context lost", file.path, view)
				}
			}
		})
	}
}

func TestInlineRulePriorityAndExplicitOverrides(t *testing.T) {
	for _, priority := range []int{100, 200, 300} {
		t.Run(fmt.Sprint(priority), func(t *testing.T) {
			config := inlineRuleFixture(t, fmt.Sprintf(`classifiers:
  override:
    when: "rule:cache"
    priority: %d
    category: review
    labels: [review]
    display:
      icon: "📙"
      name: "{meta.missing}"
`, priority))
			opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:cache@inline-demo")
			store := indexedTreeFixture(t, opts, result)
			root := loadTreeNavigator(t, store.tree, "")
			group, _ := root.row(0)
			members := loadTreeNavigator(t, store.tree, group.groupKey)
			file, ok := members.row(0)
			if !ok {
				t.Fatal("missing member")
			}
			browser := filepath.Base(filepath.Dir(filepath.Dir(file.path)))
			if priority < 200 {
				if file.presentation.icon != "🧭" || file.presentation.category != "cache.browser" || file.presentation.name != browser+":"+file.name {
					t.Fatal("lower priority overrode inline declaration", file.presentation)
				}
			} else if file.presentation.icon != "📙" || file.presentation.category != "review" || file.presentation.name != browser {
				t.Fatal("explicit override/fallback ignored in tree row", file.presentation)
			}
			if !containsString(file.presentation.labels, "cleanable") || !containsString(file.presentation.labels, "review") {
				t.Fatal("labels did not merge", file.presentation.labels)
			}
		})
	}
}

func TestInlineRuleOwnQueryDoesNotLabelDescendants(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "folder/file.tmp", "data")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  inventory:
    roots: {paths: [%q]}
    query: "type:d name:folder"
    labels: [container-only]
    rules:
      files: {query: "type:f name:*.tmp"}
`, root))
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:inventory")
	if len(result.files) != 2 {
		t.Fatal(result)
	}
	for _, file := range result.files {
		if containsString(file.presentation.labels, "container-only") != file.isDirectory() {
			t.Fatal("inline label escaped its own query", file.path, file.presentation.labels)
		}
	}
}

func TestInlineClassificationSupportsLegacySourcesAndRefOverrides(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "a.tmp", "data")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
rules:
  source:
    sources:
      - roots: {paths: [%q]}
        select: {files: "name:*.tmp"}
    category: cache
    labels: [source-label]
    display: {icon: "📦", name: "source:{entry.name}"}
  mount:
    ref: source
    priority: 200
    category: cache.browser
    labels: [mount-label]
    display: {name: "mounted:{entry.name}"}
`, root))
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:source label:source-label")
	if len(result.files) != 1 || result.files[0].presentation.name != "source:a.tmp" || result.files[0].presentation.icon != "📦" {
		t.Fatal("legacy source lost inline display", result)
	}
	_, result = scanQueryOptions(t, "--rules-file", config, "-q", "rule:mount label:mount-label")
	if len(result.files) != 1 || result.files[0].presentation.name != "mounted:a.tmp" || result.files[0].presentation.category != "cache.browser" {
		t.Fatal("ref did not use mounted properties", result)
	}
}

func TestInlineClassificationValidationAndLabelCycles(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	for _, declaration := range []string{"labels: ['']", "labels: [cleanable]\n    query: 'type:f label:cleanable'", "priority: 200\n    display: {badges: [missing-badge]}"} {
		config := configFixture(t, root, "invalid.yaml", "version: 1\nrules:\n  cache:\n    roots: {paths: ["+fmt.Sprintf("%q", root)+"]}\n    query: 'type:f'\n    "+declaration+"\n")
		if strings.Contains(declaration, "label:cleanable") {
			// Remove the earlier query so the cycle, not a duplicate YAML key, is tested.
			config = configFixture(t, root, "cycle.yaml", fmt.Sprintf("version: 1\nrules:\n  cache:\n    roots: {paths: [%q]}\n    %s\n", root, declaration))
		}
		if _, _, err := parseOptions([]string{"--rules-file", config, "-q", "rule:cache"}, io.Discard); err == nil {
			t.Fatal("invalid inline classifier was accepted", declaration)
		}
	}
}

func TestInlineRuleNamespacedBadges(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "a.tmp", "data")
	config := configFixture(t, root, "rules.yaml", fmt.Sprintf(`version: 1
namespace: team
badges:
  rebuildable: {icon: "♻️", label: Team cache}
rules:
  cache:
    roots: {paths: [%q]}
    query: "type:f name:*.tmp"
    labels: [cleanable]
    display: {badges: [rebuildable]}
`, root))
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:cache@team")
	if len(result.files) != 1 || !containsString(result.files[0].presentation.badges, "rebuildable@team") {
		t.Fatal("inline badge lost its defining namespace", result)
	}
}

func TestInlineTemplatePayloadBackwardCompatibility(t *testing.T) {
	for version := byte(1); version <= 3; version++ {
		value := sqliteEntryPayload{Presentation: sqlitePresentation{Ready: true, Name: "a.tmp"}}
		if version >= 2 {
			value.TreeReady = true
			value.Tree = []treeMatch{{Node: "cache.files@team", Root: "/cache/Chrome"}}
		}
		if version >= 3 {
			value.Presentation.Templates[0] = "{root.name}:{entry.name}"
			value.Presentation.TemplateRules[0] = "cache@team"
		}
		data, err := encodeSQLitePayload(value)
		if err != nil || data[0] != version {
			t.Fatal("wrong payload version", version, err)
		}
		var decoded sqliteEntryPayload
		if err := decodeSQLitePayload(data, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded.TreeReady != value.TreeReady || decoded.Presentation.TemplateRules != value.Presentation.TemplateRules || decoded.Presentation.Templates != value.Presentation.Templates {
			t.Fatal("payload lost template context", version, decoded)
		}
	}
	legacy, _ := json.Marshal(sqliteEntryPayload{Presentation: sqlitePresentation{Ready: true, Name: "old-json"}})
	var decoded sqliteEntryPayload
	if err := decodeSQLitePayload(legacy, &decoded); err != nil || decoded.Presentation.Name != "old-json" {
		t.Fatal("old JSON payload stopped loading", err)
	}
}

func TestInlineDisplayUsesEachMountedRowRoot(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "ChromeA/Default/a.tmp", "shared physical entry")
	config := configFixture(t, root, "roots.yaml", fmt.Sprintf(`version: 1
rules:
  cache:
    labels: [cleanable]
    aggregate: {id: all, name: All}
    display: {name: "{root.name}:{entry.name}"}
    rules:
      browser:
        roots: {paths: [%q]}
        query: "type:f name:*.tmp"
        aggregate: {id: browser, name: "{root.name}"}
      profile:
        roots: {paths: [%q]}
        query: "type:f name:*.tmp"
        aggregate: {id: profile, name: "{root.name}"}
`, filepath.Join(root, "ChromeA"), filepath.Join(root, "ChromeA/Default")))
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:cache")
	if len(result.files) != 1 {
		t.Fatal("physical entry was not deduplicated", result)
	}
	store := indexedTreeFixture(t, opts, result)
	outer, _ := loadTreeNavigator(t, store.tree, "").row(0)
	groups := loadTreeNavigator(t, store.tree, outer.groupKey)
	if len(groups.refs) != 2 {
		t.Fatal("source groups missing", groups.refs)
	}
	for rank := range groups.refs {
		group, _ := groups.row(rank)
		member, ok := loadTreeNavigator(t, store.tree, group.groupKey).row(0)
		if !ok || member.presentation.name != group.name+":a.tmp" {
			t.Fatal("inline template reused another root's context", group.name, member.presentation.name)
		}
	}
}

func TestInlineChildWinsEqualPriorityWithLegacyRules(t *testing.T) {
	_ = ruleStoreFixture(t)
	root := t.TempDir()
	writeFixture(t, root, "a.tmp", "data")
	config := configFixture(t, root, "priority.yaml", fmt.Sprintf(`version: 1
namespace: team
rules:
  z-parent:
    roots: {paths: [%q]}
    labels: [parent]
    display: {icon: parent}
    rules:
      child:
        query: "type:f name:*.tmp"
        category: child
        labels: [child]
        display: {icon: child}
  z-parent0:
    sources:
      - roots: {paths: [%q]}
        select: {files: "name:*.tmp"}
    labels: [legacy]
    display: {icon: legacy}
`, root, root))
	for i := 0; i < 5; i++ {
		_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:z-parent@team or rule:z-parent0@team")
		if len(result.files) != 1 || result.files[0].presentation.icon != "child" || result.files[0].presentation.category != "child" {
			t.Fatal("equal-priority child did not consistently override parent", result)
		}
	}
}
