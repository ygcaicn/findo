package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalExtensionNamespaceModes(t *testing.T) {
	for _, test := range []struct{ name, extension, current, target string }{
		{"string preserves", "base.yaml", "child", "base"},
		{"object preserves", "{source: base.yaml}", "child", "base"},
		{"explicit path", "{path: base.yaml}", "child", "base"},
		{"explicit path renamed", "{path: base.yaml, namespace: team}", "child", "team"},
		{"rename", "{source: base.yaml, namespace: team}", "child", "team"},
		{"current", "{source: base.yaml, namespace: .}", "child", "child"},
		{"current without namespace", "{source: base.yaml, namespace: .}", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			ruleStoreFixture(t)
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			configFixture(t, root, "base.yaml", `version: 1
namespace: base
rules:
  leaf:
    aliases: [docs]
    query: rule:doc@core
    display: {badges: [saved]}
  self:
    query: 'rule:leaf@base or rule:docs@base'
  tree:
    rules:
      member: {ref: leaf@base}
  source:
    sources:
      - select: {files: 'rule:leaf@base'}
classifiers:
  mark:
    when: rule:self@base
    display: {badges: [saved@base]}
badges:
  saved: {icon: '*', label: Saved}
`)
			child := configFixture(t, root, "child.yaml", fmt.Sprintf("version: 1\nnamespace: %q\nextends: [%s]\n", test.current, test.extension))
			sample := writeFixture(t, root, "sample.pdf", "data").path
			configuration, err := loadConfiguration([]string{child})
			if err != nil {
				t.Fatal(err)
			}
			suffix := ""
			if test.target != "" {
				suffix = "@" + test.target
			}
			if configuration.RuleOrigins["self"+suffix] == "" || len(configuration.Files) != 2 {
				t.Fatal("missing imported rules or provenance", configuration.RuleOrigins, configuration.Files)
			}
			if test.target != "base" && configuration.RuleOrigins["self@base"] != "" {
				t.Fatal("original namespace leaked from remapped import")
			}
			catalog, err := newRuleCatalog(configuration.Presets)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := newPresentationEngine(configuration, catalog); err != nil {
				t.Fatal("classifier/badge references were not remapped", err)
			}
			for _, id := range []string{"self", "tree", "source"} {
				_, result := scanQueryOptions(t, root, "--rules-file", child, "-q", "rule:"+id+suffix)
				assertScanPaths(t, result, []string{sample})
			}
		})
	}
}

func TestExtensionNamespaceNestedImportsAndConflicts(t *testing.T) {
	ruleStoreFixture(t)
	root := t.TempDir()
	configFixture(t, root, "base.yaml", "version: 1\nnamespace: base\nrules:\n  leaf: {query: rule:doc@core}\n  self: {query: rule:leaf@base}\n")
	configFixture(t, root, "middle.yaml", "version: 1\nnamespace: middle\nextends: [{source: base.yaml, namespace: .}]\nrules:\n  combined: {query: rule:self@middle}\n")
	child := configFixture(t, root, "child.yaml", `version: 1
namespace: child
extends:
  - {source: middle.yaml, namespace: one}
  - {source: middle.yaml, namespace: two}
  - {source: middle.yaml, namespace: one}
`)
	configuration, err := loadConfiguration([]string{child})
	if err != nil {
		t.Fatal(err)
	}
	if len(configuration.Files) != 3 {
		t.Fatal("duplicate snapshot identities", configuration.Files)
	}
	catalog, err := newRuleCatalog(configuration.Presets)
	if err != nil {
		t.Fatal(err)
	}
	for _, namespace := range []string{"one", "two"} {
		query, err := parseListSearchWithRules("rule:combined@"+namespace, catalog)
		if err != nil || !query.matches(fileEntry{name: "sample.pdf", path: "/work/sample.pdf"}) {
			t.Fatal("nested namespace did not follow current import", namespace, err)
		}
	}
	for _, override := range []bool{false, true} {
		configFixture(t, root, "child.yaml", fmt.Sprintf("version: 1\nnamespace: child\nextends: [{source: base.yaml, namespace: .}]\nrules:\n  leaf: {override: %t, query: rule:photo@core}\n", override))
		configuration, err := loadConfiguration([]string{child})
		if !override {
			if err == nil || !strings.Contains(err.Error(), "override") {
				t.Fatal("implicit replacement accepted", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		catalog, err := newRuleCatalog(configuration.Presets)
		if err != nil {
			t.Fatal(err)
		}
		query, err := parseListSearchWithRules("rule:self@child", catalog)
		if err != nil || !query.matches(fileEntry{name: "sample.jpg", path: "/work/sample.jpg"}) {
			t.Fatal("explicit override did not affect imported reference", err)
		}
	}
}

func TestExtensionNamespaceValidationAndCycles(t *testing.T) {
	for _, value := range []string{`null`, `""`, `{}`, `{"source":"base.yaml","namespace":""}`, `{"source":"base.yaml","namespace":"core"}`, `{"source":"base.yaml","namespace":"bad.name"}`, `{"source":"base.yaml","typo":true}`, `42`,
		`{"url":"http://example.test/base.yaml"}`, `{"url":"https://example.test/base.yaml","path":" "}`, `{"path":"https://example.test/base.yaml"}`,
		`{"source":"https://example.test/base.yaml","url":"https://other.test/base.yaml"}`, `{"source":"base.yaml","path":"other.yaml"}`} {
		var extension ruleExtension
		if err := json.Unmarshal([]byte(value), &extension); err == nil {
			t.Fatal("invalid extension accepted", value)
		}
	}
	ruleStoreFixture(t)
	root := t.TempDir()
	first := configFixture(t, root, "first.yaml", "version: 1\nnamespace: first\nextends: [{source: second.yaml, namespace: renamed}]\n")
	configFixture(t, root, "second.yaml", "version: 1\nnamespace: second\nextends: [{source: first.yaml, namespace: .}]\n")
	if _, err := loadConfiguration([]string{first}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatal("namespace remapping bypassed cycle detection", err)
	}
}

func TestRemoteExtensionNamespaceModesAndParentUpdate(t *testing.T) {
	for _, mode := range []string{"", "team", "."} {
		t.Run("namespace="+mode, func(t *testing.T) {
			store := ruleStoreFixture(t)
			parentVersion, leafQuery := "1.0.0", "rule:doc@core"
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				endpoint := "https://" + r.Host
				if r.URL.Path == "/base" {
					fmt.Fprintf(w, "schema_version: 1\nnamespace: base\nversion: %s\nupdate_url: %s/base\nmin_findo_version: 0.10.0\nconfig:\n  version: 1\n  rules:\n    leaf: {query: %s}\n    self: {query: rule:leaf@base}\n", parentVersion, endpoint, leafQuery)
					return
				}
				extension := endpoint + "/base"
				if mode != "" {
					extension = fmt.Sprintf("{source: %s, namespace: %s}", extension, mode)
				}
				fmt.Fprintf(w, "schema_version: 1\nnamespace: child\nversion: 1.0.0\nupdate_url: %s/child\nmin_findo_version: 0.10.0\nextends: [%s]\nconfig: {version: 1}\n", endpoint, extension)
			}))
			defer server.Close()
			store.client = server.Client()
			runRuleFixture(t, store, "add", server.URL+"/child")
			target := mode
			if mode == "" {
				target = "base"
			}
			if mode == "." {
				target = "child"
			}
			check := func(name string) {
				configuration, err := loadConfiguration(nil)
				if err != nil {
					t.Fatal(err)
				}
				if mode != "" && configuration.RuleOrigins["self@base"] != "" {
					t.Fatal("dependency loaded a second time in its original namespace")
				}
				catalog, err := newRuleCatalog(configuration.Presets)
				if err != nil {
					t.Fatal(err)
				}
				query, err := parseListSearchWithRules("rule:self@"+target, catalog)
				if err != nil || !query.matches(fileEntry{name: name, path: "/work/" + name}) {
					t.Fatal("imported rule does not use current parent snapshot", err)
				}
			}
			check("sample.pdf")
			parentVersion, leafQuery = "1.1.0", "rule:photo@core"
			runRuleFixture(t, store, "update", "base")
			check("sample.jpg")
			if err := store.runCommand(context.Background(), []string{"disable", "base"}, io.Discard); err == nil {
				t.Fatal("disabled source still required by remapped child")
			}
		})
	}
}
