package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func snapshotRulePackFixture(t *testing.T, id, version, updateURL, query string, extensions ...ruleExtension) []byte {
	t.Helper()
	var pack rulePack
	if err := json.Unmarshal(rulePackFixture(id, version, query), &pack); err != nil {
		t.Fatal(err)
	}
	pack.UpdateURL, pack.Extends = updateURL, extensions
	data, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRulePackExplicitPathsResolveNestedOfflineSnapshots(t *testing.T) {
	store := ruleStoreFixture(t)
	root := t.TempDir()
	const teamURL = "https://example.test/team.yaml"
	const baseURL = "https://example.test/base.yaml"
	const leafURL = "https://example.test/leaf.yaml"
	current := "."
	leaf := snapshotRulePackFixture(t, "leaf", "1.0.0", leafURL, "rule:doc@core")
	base := snapshotRulePackFixture(t, "base", "1.0.0", baseURL, "rule:leaf-rule", ruleExtension{URL: leafURL, Path: "nested/leaf snapshot.json", Namespace: &current})
	team := snapshotRulePackFixture(t, "team", "1.0.0", teamURL, "rule:base-rule", ruleExtension{URL: baseURL, Path: "payload/vendor rules.json", Namespace: &current})
	seed := configFixture(t, root, "team.yaml", string(team))
	configFixture(t, root, "payload/vendor rules.json", string(base))
	configFixture(t, root, "payload/nested/leaf snapshot.json", string(leaf))
	requests := 0
	store.client = &http.Client{Transport: ruleFixtureTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		return nil, fmt.Errorf("offline")
	})}
	runRuleFixture(t, store, "add", teamURL, "--file", seed)
	registry, err := store.readRegistry()
	if err != nil || len(registry.Sources) != 3 {
		t.Fatal("nested snapshots were not installed", registry, err)
	}
	// Installed dependencies survive removal of the original bundled files.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	before := requests
	configuration, err := loadConfiguration(nil)
	if err != nil {
		t.Fatal(err)
	}
	if requests != before || configuration.RuleOrigins["leaf-rule@team"] != "leaf@1.0.0" {
		t.Fatal("startup lost the imported snapshot or used the network", configuration.RuleOrigins)
	}
	catalog, err := newRuleCatalog(configuration.Presets)
	if err != nil {
		t.Fatal(err)
	}
	query, err := parseListSearchWithRules("rule:team-rule@team", catalog)
	if err != nil || !query.matches(fileEntry{name: "sample.pdf", path: "/work/sample.pdf"}) {
		t.Fatal("nested snapshots did not preserve namespace mappings", err)
	}
}

func TestRulePackURLAndPathSelectNewestSnapshot(t *testing.T) {
	for _, test := range []struct {
		name, onlineVersion, cachedVersion, want, failure string
		missing, pinned, changedContent, changedID        bool
	}{
		{name: "offline bundle", want: "1.0.0"},
		{name: "newer online", onlineVersion: "1.1.0", want: "1.1.0"},
		{name: "older online", onlineVersion: "0.9.0", want: "1.0.0"},
		{name: "missing bundle online", onlineVersion: "1.1.0", missing: true, want: "1.1.0"},
		{name: "newer cached", cachedVersion: "1.2.0", onlineVersion: "1.1.0", want: "1.2.0"},
		{name: "missing bundle cached", cachedVersion: "1.2.0", missing: true, want: "1.2.0"},
		{name: "pinned cached", cachedVersion: "0.9.0", onlineVersion: "1.1.0", pinned: true, want: "0.9.0"},
		{name: "missing all", missing: true, failure: "offline"},
		{name: "same version changed", onlineVersion: "1.0.0", changedContent: true, failure: "inconsistent snapshot"},
		{name: "online namespace changed", onlineVersion: "1.1.0", changedID: true, failure: "changed namespace"},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := ruleStoreFixture(t)
			root := t.TempDir()
			const parentURL = "https://example.test/vendor/base.yaml"
			const childURL = "https://example.test/child.yaml"
			if test.cachedVersion != "" {
				registry := rulePackRegistry{Version: 1}
				cached := snapshotRulePackFixture(t, "base", test.cachedVersion, parentURL, "rule:doc@core")
				if _, err := store.stage(&registry, parentURL, cached, "base"); err != nil {
					t.Fatal(err)
				}
				registry.Sources[0].Trusted, registry.Sources[0].Pinned = true, test.pinned
				if err := store.saveRegistry(registry); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(store.registryPath())
			child := snapshotRulePackFixture(t, "child", "1.0.0", childURL, "rule:base-rule@base", ruleExtension{URL: parentURL, Path: "bundled/unrelated-name.json"})
			seed := configFixture(t, root, "child.yaml", string(child))
			if !test.missing {
				local := snapshotRulePackFixture(t, "base", "1.0.0", parentURL, "rule:doc@core")
				configFixture(t, root, "bundled/unrelated-name.json", string(local))
			}
			store.client = &http.Client{Transport: ruleFixtureTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.String() != parentURL || test.onlineVersion == "" {
					return nil, fmt.Errorf("offline")
				}
				id, query := "base", "rule:doc@core"
				if test.changedID {
					id = "other"
				}
				if test.changedContent {
					query = "rule:photo@core"
				}
				data := snapshotRulePackFixture(t, id, test.onlineVersion, parentURL, query)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{}}, nil
			})}
			err := store.runCommand(context.Background(), []string{"add", childURL, "--file", seed, "--trust"}, io.Discard)
			if test.failure != "" {
				if err == nil || !strings.Contains(err.Error(), test.failure) {
					t.Fatal("expected failure", test.failure, err)
				}
				after, _ := os.ReadFile(store.registryPath())
				if !bytes.Equal(before, after) {
					t.Fatal("failed dependency changed active rules")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			registry, err := store.readRegistry()
			if err != nil {
				t.Fatal(err)
			}
			source := ruleSourceFixture(t, registry, "base")
			if source.Current.Version != test.want || source.Pinned != test.pinned {
				t.Fatal("wrong inherited snapshot selected", source)
			}
		})
	}
}

func TestDownloadedRulePacksDoNotResolveLocalPaths(t *testing.T) {
	store := ruleStoreFixture(t)
	const childURL = "https://example.test/child.yaml"
	const parentURL = "https://example.test/parent.yaml"
	// An absolute path in a downloaded manifest has no local snapshot context.
	invalid := configFixture(t, t.TempDir(), "invalid.yaml", "invalid YAML [")
	child := snapshotRulePackFixture(t, "child", "1.0.0", childURL, "rule:parent-rule@parent", ruleExtension{URL: parentURL, Path: invalid})
	parent := snapshotRulePackFixture(t, "parent", "1.0.0", parentURL, "rule:doc@core")
	store.client = &http.Client{Transport: ruleFixtureTransport(func(request *http.Request) (*http.Response, error) {
		data := parent
		if request.URL.String() == childURL {
			data = child
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{}}, nil
	})}
	runRuleFixture(t, store, "add", childURL)
	registry, err := store.readRegistry()
	if err != nil || ruleSourceFixture(t, registry, "parent").Current.Version != "1.0.0" {
		t.Fatal("downloaded manifest used an unrelated local path", err)
	}
}

func TestLocalExtensionURLAndPath(t *testing.T) {
	store := ruleStoreFixture(t)
	root := t.TempDir()
	parentURL := "https://example.test/base.yaml"
	parent := snapshotRulePackFixture(t, "base", "1.0.0", parentURL, "rule:doc@core")
	local := configFixture(t, root, "bundled/base.json", string(parent))
	child := configFixture(t, root, "child.yaml", fmt.Sprintf("version: 1\nnamespace: child\nextends: [{url: %s, path: bundled/base.json, namespace: .}]\n", parentURL))
	configuration, err := loadConfiguration([]string{child})
	if err != nil || configuration.RuleOrigins["base-rule@child"] != local {
		t.Fatal("local path was not resolved against declaring YAML", err)
	}
	registry := rulePackRegistry{Version: 1}
	if _, err := store.stage(&registry, parentURL, parent, "base"); err != nil {
		t.Fatal(err)
	}
	registry.Sources[0].Trusted = true
	if err := store.saveRegistry(registry); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	configuration, err = loadConfiguration([]string{child})
	if err != nil || configuration.RuleOrigins["base-rule@child"] != "base@1.0.0" {
		t.Fatal("missing local path did not use installed URL snapshot", err)
	}
	// A path by itself remains valid for local configuration inheritance.
	configFixture(t, filepath.Dir(child), "path-only.yaml", "version: 1\nrules:\n  docs: {query: rule:doc@core}\n")
	configFixture(t, root, "child.yaml", "version: 1\nextends: [{path: ./path-only.yaml}]\n")
	if _, err := loadConfiguration([]string{child}); err != nil {
		t.Fatal(err)
	}
}
