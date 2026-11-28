package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func officialRulePackFixture(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "rules", "official.yaml")
}
func installOfficialRulesFixture(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", "")
	store, err := newRulePackStore()
	if err != nil {
		t.Fatal(err)
	}
	store.client = officialFixtureClient(t, nil, true)
	if err := store.runCommand(context.Background(), []string{"add", officialRulePackURL, "--file", officialRulePackFixture(t), "--if-missing"}, io.Discard); err != nil {
		t.Fatal(err)
	}
}
func rulePackFixture(id, version, query string) []byte {
	config := map[string]any{"version": 1, "rules": map[string]any{id + "-rule": map[string]any{"query": query}}}
	data, _ := json.Marshal(map[string]any{"schema_version": 1, "namespace": id, "update_url": "https://fixture.invalid/source", "version": version, "min_findo_version": "0.9.0", "config": config})
	return data
}
func ruleStoreFixture(t *testing.T) rulePackStore {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	store, err := newRulePackStore()
	if err != nil {
		t.Fatal(err)
	}
	return store
}
func runRuleFixture(t *testing.T, store rulePackStore, args ...string) string {
	t.Helper()
	previousLanguage := language()
	defer func() { _ = setLanguage(previousLanguage) }()
	var out bytes.Buffer
	if len(args) > 0 && (args[0] == "add" || args[0] == "update") {
		args = append(args, "--trust")
	}
	if err := store.runCommand(context.Background(), args, &out); err != nil {
		t.Fatal(args, err)
	}
	return out.String()
}
func TestRulePackLifecycleAndOfflineStartup(t *testing.T) {
	store := ruleStoreFixture(t)
	content := rulePackFixture("sample", "1.0.0", "rule:doc")
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(bytes.ReplaceAll(content, []byte("https://fixture.invalid/source"), []byte("https://"+r.Host+r.URL.Path)))
	}))
	defer server.Close()
	store.client = server.Client()
	runRuleFixture(t, store, "add", server.URL)
	listing := runRuleFixture(t, store, "list")
	if !strings.Contains(listing, "sample · 1.0.0") || !strings.Contains(listing, server.URL) {
		t.Fatal(listing)
	}
	before := requests.Load()
	configuration, err := loadConfiguration(nil)
	if err != nil || requests.Load() != before {
		t.Fatal("startup used network", err)
	}
	if configuration.RuleOrigins["sample-rule@sample"] != "sample@1.0.0" {
		t.Fatal(configuration.RuleOrigins)
	}
	firstFiles := append([]string(nil), configuration.Files...)
	content = rulePackFixture("sample", "1.1.0", "rule:photo")
	runRuleFixture(t, store, "update")
	configuration, err = loadConfiguration(nil)
	if err != nil || configuration.RuleOrigins["sample-rule@sample"] != "sample@1.1.0" || configuration.Files[0] == firstFiles[0] {
		t.Fatal("updated pack not loaded or index identity unchanged", err)
	}
	history := runRuleFixture(t, store, "history", "sample")
	if !strings.Contains(history, "1.0.0") || !strings.Contains(history, "1.1.0 *") {
		t.Fatal(history)
	}
	runRuleFixture(t, store, "rollback", "sample", "1.0.0")
	before = requests.Load()
	runRuleFixture(t, store, "update")
	if requests.Load() != before {
		t.Fatal("pinned source fetched an update")
	}
	runRuleFixture(t, store, "update", "--unpin", "sample")
	runRuleFixture(t, store, "del", server.URL)
	configuration, err = loadConfiguration(nil)
	if err != nil || configuration.RuleOrigins["sample-rule@sample"] != "" {
		t.Fatal("deleted source still loaded", err)
	}
	// Reading an empty registry never recreates the official subscription.
	if err := store.runCommand(context.Background(), []string{"del", server.URL}, io.Discard); err == nil {
		t.Fatal("unknown URL deleted")
	}
}
func TestRulePackFailedChangesPreserveActiveRegistry(t *testing.T) {
	store := ruleStoreFixture(t)
	content := rulePackFixture("sample", "1.0.0", "rule:doc")
	status := http.StatusOK
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write(bytes.ReplaceAll(content, []byte("https://fixture.invalid/source"), []byte("https://"+r.Host+r.URL.Path)))
	}))
	defer server.Close()
	store.client = server.Client()
	runRuleFixture(t, store, "add", server.URL)
	original, _ := os.ReadFile(store.registryPath())
	for _, failure := range []string{"http", "malformed", "same version changed", "downgrade", "cycle", "future findo", "invalid resolver", "oversize", "changed id"} {
		t.Run(failure, func(t *testing.T) {
			status = http.StatusOK
			switch failure {
			case "http":
				status = http.StatusServiceUnavailable
			case "malformed":
				content = []byte("invalid")
			case "same version changed":
				content = rulePackFixture("sample", "1.0.0", "rule:photo")
			case "downgrade":
				content = rulePackFixture("sample", "0.9.0", "rule:doc")
			case "cycle":
				content = rulePackFixture("sample", "1.1.0", "rule:sample-rule")
			case "future findo":
				content = bytes.Replace(rulePackFixture("sample", "1.1.0", "rule:doc"), []byte(`"min_findo_version":"0.9.0"`), []byte(`"min_findo_version":"999.0.0"`), 1)
			case "invalid resolver":
				content = []byte(`{"schema_version":1,"namespace":"sample","update_url":"https://fixture.invalid/source","version":"1.1.0","min_findo_version":"0.9.0","config":{"version":1,"rules":{"remote":{"sources":[{"roots":{"resolver":{"command":[]}},"select":{"files":true}}]}}}}`)
			case "oversize":
				content = bytes.Repeat([]byte("x"), maxRulePackBytes+1)
			case "changed id":
				content = rulePackFixture("different", "1.1.0", "rule:doc")
			}
			if err := store.runCommand(context.Background(), []string{"update"}, io.Discard); err == nil {
				t.Fatal("invalid update succeeded")
			}
			after, _ := os.ReadFile(store.registryPath())
			if !bytes.Equal(original, after) {
				t.Fatal("failed update changed registry")
			}
			if _, err := loadConfiguration(nil); err != nil {
				t.Fatal("failed update damaged active pack", err)
			}
		})
	}
}
func TestRulePackDeleteChecksDependenciesAndUsesURL(t *testing.T) {
	store := ruleStoreFixture(t)
	contents := map[string][]byte{"/base": rulePackFixture("base", "1.0.0", "rule:doc"), "/dependent": rulePackFixture("dependent", "1.0.0", "rule:base-rule")}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.ReplaceAll(contents[r.URL.Path], []byte("https://fixture.invalid/source"), []byte("https://"+r.Host+r.URL.Path)))
	}))
	defer server.Close()
	store.client = server.Client()
	base, dependent := server.URL+"/base", server.URL+"/dependent"
	runRuleFixture(t, store, "add", base)
	runRuleFixture(t, store, "add", dependent)
	original, _ := os.ReadFile(store.registryPath())
	for _, parameter := range []string{"base", base} {
		if err := store.runCommand(context.Background(), []string{"del", parameter}, io.Discard); err == nil {
			t.Fatal("removed source with dependents or accepted id as URL")
		}
	}
	after, _ := os.ReadFile(store.registryPath())
	if !bytes.Equal(original, after) {
		t.Fatal("failed delete changed registry")
	}
	runRuleFixture(t, store, "del", dependent)
	runRuleFixture(t, store, "del", base)
}
func TestRulePackOfficialSeedIsIdempotentAndCoreWorksWithoutPacks(t *testing.T) {
	store := ruleStoreFixture(t)
	listing := runRuleFixture(t, store, "list")
	if !strings.Contains(listing, "xcode@core") || strings.Contains(listing, "coredevice-deltas") {
		t.Fatal(listing)
	}
	if _, err := os.Stat(store.root); !os.IsNotExist(err) {
		t.Fatal("listing created configuration")
	}
	installOfficialRulesFixture(t)
	listing = runRuleFixture(t, store, "list")
	if !strings.Contains(listing, "official · 1.1.2") || !strings.Contains(listing, "coredevice-deltas") {
		t.Fatal(listing)
	}
	original, _ := os.ReadFile(store.registryPath())
	runRuleFixture(t, store, "add", officialRulePackURL, "--file", officialRulePackFixture(t), "--if-missing")
	after, _ := os.ReadFile(store.registryPath())
	if !bytes.Equal(original, after) {
		t.Fatal("installer changed existing subscription")
	}
	runRuleFixture(t, store, "del", officialRulePackURL)
	if _, err := loadConfiguration(nil); err != nil {
		t.Fatal("core cleanup failed after official delete", err)
	}
}
func TestRulePackBulkUpdateIsAtomicAndChecksLocalConfiguration(t *testing.T) {
	store := ruleStoreFixture(t)
	contents := map[string][]byte{"/one": rulePackFixture("one", "1.0.0", "rule:doc"), "/two": rulePackFixture("two", "1.0.0", "rule:photo")}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.ReplaceAll(contents[r.URL.Path], []byte("https://fixture.invalid/source"), []byte("https://"+r.Host+r.URL.Path)))
	}))
	defer server.Close()
	store.client = server.Client()
	runRuleFixture(t, store, "add", server.URL+"/one")
	runRuleFixture(t, store, "add", server.URL+"/two")
	original, _ := os.ReadFile(store.registryPath())
	contents["/one"] = rulePackFixture("one", "1.1.0", "rule:video")
	contents["/two"] = []byte("broken")
	if err := store.runCommand(context.Background(), []string{"update"}, io.Discard); err == nil {
		t.Fatal("partial update succeeded")
	}
	after, _ := os.ReadFile(store.registryPath())
	if !bytes.Equal(original, after) {
		t.Fatal("partial update committed")
	}
	home, _ := os.UserHomeDir()
	configFixture(t, home, ".config/findo/rules.yaml", "version: 1\nrules:\n  local:\n    query: 'rule:one-rule'\n")
	if err := store.runCommand(context.Background(), []string{"del", server.URL + "/one"}, io.Discard); err == nil {
		t.Fatal("delete invalidated user's local rule")
	}
}
func TestRulePackChecksumAndArguments(t *testing.T) {
	store := ruleStoreFixture(t)
	installOfficialRulesFixture(t)
	registry, err := store.readRegistry()
	if err != nil {
		t.Fatal(err)
	}
	object := store.objectPath(registry.Sources[0].Current.SHA256)
	if err := os.WriteFile(object, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfiguration(nil); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"del"}, {"add", "http://example.com"}, {"update", "one", "two"}, {"list", "extra"}, {"rollback", "official"}, {"del", "https://example.com", "--file", "local"}, {"list", "--unpin"}} {
		if err := store.runCommand(context.Background(), args, io.Discard); err == nil {
			t.Fatal(fmt.Sprint(args), "accepted")
		}
	}
	var out bytes.Buffer
	if err := Run([]string{"rule", "--help"}, &out); err != nil || !strings.Contains(out.String(), "rule del <url>") {
		t.Fatal(err, out.String())
	}
}

func TestRulePackYAMLInheritanceNamespacesAndSelfUpdate(t *testing.T) {
	store := ruleStoreFixture(t)
	var childVersion = "1.0.0"
	var fetchedBootstrap, fetchedUpdate atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		baseURL := "https://" + r.Host
		switch r.URL.Path {
		case "/base.yaml":
			fmt.Fprintf(w, "schema_version: 1\nnamespace: base\nversion: 1.0.0\nupdate_url: %s/base.yaml\nmin_findo_version: 0.9.0\nconfig:\n  version: 1\n  rules:\n    clean:\n      query: 'rule:doc@core'\n", baseURL)
		case "/bootstrap.yaml", "/child.yaml":
			if r.URL.Path == "/bootstrap.yaml" {
				fetchedBootstrap.Add(1)
			} else {
				fetchedUpdate.Add(1)
			}
			fmt.Fprintf(w, "schema_version: 1\nnamespace: child\nversion: %s\nupdate_url: %s/child.yaml\nmin_findo_version: 0.9.0\nextends: [%s/base.yaml]\nconfig:\n  version: 1\n  rules:\n    clean:\n      query: 'rule:photo@core'\n    combined:\n      query: 'rule:clean or rule:clean@base'\n", childVersion, baseURL, baseURL)
		}
	}))
	defer server.Close()
	store.client = server.Client()
	runRuleFixture(t, store, "add", server.URL+"/bootstrap.yaml")
	registry, err := store.readRegistry()
	if err != nil || len(registry.Sources) != 2 {
		t.Fatal("parent was not installed", err)
	}
	config, err := loadConfiguration(nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := newRuleCatalog(config.Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseListSearchWithRules("rule:clean", catalog); err == nil || !strings.Contains(err.Error(), "rule:clean@base") || !strings.Contains(err.Error(), "rule:clean@child") {
		t.Fatal("ambiguity missing alternatives", err)
	}
	query, err := parseListSearchWithRules("rule:combined@child", catalog)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sample.pdf", "photo.jpg"} {
		file := fileEntry{name: name, path: "/work/" + name, foldedName: name, foldedPath: "/work/" + name}
		if !query.matches(file) {
			t.Fatalf("scoped inheritance did not match %s", name)
		}
	}
	// No network access is required to compile or query the inherited snapshot.
	if fetchedBootstrap.Load() != 1 || fetchedUpdate.Load() != 0 {
		t.Fatal("unexpected bootstrap requests")
	}
	childVersion = "1.1.0"
	runRuleFixture(t, store, "update", "child")
	if fetchedBootstrap.Load() != 1 || fetchedUpdate.Load() != 1 {
		t.Fatal("update did not follow self-contained update_url")
	}
	if err := store.runCommand(context.Background(), []string{"del", server.URL + "/base.yaml"}, io.Discard); err == nil {
		t.Fatal("deleted inherited parent")
	}
	if err := store.runCommand(context.Background(), []string{"disable", "base"}, io.Discard); err == nil {
		t.Fatal("disabled active inherited parent")
	}
	runRuleFixture(t, store, "disable", "child")
	runRuleFixture(t, store, "disable", "base")
	if err := store.runCommand(context.Background(), []string{"enable", "child"}, io.Discard); err == nil {
		t.Fatal("enabled child without active parent")
	}
	runRuleFixture(t, store, "enable", "base")
	runRuleFixture(t, store, "enable", "child")
	runRuleFixture(t, store, "del", server.URL+"/child.yaml")
	runRuleFixture(t, store, "del", server.URL+"/base.yaml")
}
func TestRulePackTrustDeclineAndSourceChanges(t *testing.T) {
	store := ruleStoreFixture(t)
	content := rulePackFixture("sample", "1.0.0", "rule:doc")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.ReplaceAll(content, []byte("https://fixture.invalid/source"), []byte("https://"+r.Host+r.URL.Path)))
	}))
	defer server.Close()
	store.client = server.Client()
	store.input = strings.NewReader("n\n")
	var out bytes.Buffer
	if err := store.runCommand(context.Background(), []string{"add", server.URL}, &out); err == nil {
		t.Fatal("untrusted pack activated")
	}
	if !strings.Contains(out.String(), "update_url:") || !strings.Contains(out.String(), "rule:sample-rule@sample") || !strings.Contains(out.String(), "[y/N]") {
		t.Fatal("risk disclosure incomplete", out.String())
	}
	if _, err := os.Stat(store.registryPath()); !os.IsNotExist(err) {
		t.Fatal("declined trust wrote registry")
	}
	store.input = strings.NewReader("yes\n")
	if err := store.runCommand(context.Background(), []string{"add", server.URL}, io.Discard); err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(store.registryPath())
	// Moving the update URL invalidates the existing trust grant.
	content = bytes.Replace(rulePackFixture("sample", "1.1.0", "rule:doc"), []byte("https://fixture.invalid/source"), []byte(server.URL+"/moved"), 1)
	store.input = strings.NewReader("\n")
	if err := store.runCommand(context.Background(), []string{"update"}, io.Discard); err == nil {
		t.Fatal("changed update URL bypassed confirmation")
	}
	after, _ := os.ReadFile(store.registryPath())
	if !bytes.Equal(original, after) {
		t.Fatal("declined update changed active registry")
	}
}
func TestLocalRuleInheritanceAndNamespaces(t *testing.T) {
	store := ruleStoreFixture(t)
	root := t.TempDir()
	base := configFixture(t, root, "base.yaml", "version: 1\nnamespace: base\nrules:\n  clean:\n    query: 'rule:doc@core'\n")
	child := configFixture(t, root, "child.yaml", "version: 1\nnamespace: child\nextends: [base.yaml]\nrules:\n  clean:\n    query: 'rule:photo@core'\n  combined:\n    query: 'rule:clean or rule:clean@base'\n")
	config, err := loadConfiguration([]string{child})
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Files) != 2 || config.Files[0] != base || config.Files[1] != child {
		t.Fatal("inheritance provenance missing", config.Files)
	}
	catalog, err := newRuleCatalog(config.Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseListSearchWithRules("rule:clean", catalog); err == nil {
		t.Fatal("ambiguous local name accepted")
	}
	if _, err := parseListSearchWithRules("rule:combined@child", catalog); err != nil {
		t.Fatal(err)
	}
	configFixture(t, root, "base.yaml", "version: 1\nextends: [child.yaml]\nrules:\n  base:\n    query: 'rule:doc'\n")
	if _, err := loadConfiguration([]string{child}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatal("local inheritance cycle not detected", err)
	}
	// A local package envelope can be previewed without subscribing or downloading.
	if _, err := loadConfigurationWithPacks([]string{filepath.Join(filepath.Dir(officialRulePackFixture(t)), "macos-caches.yaml")}, store, rulePackRegistry{Version: 1}); err != nil {
		t.Fatal(err)
	}
}
func TestRulePackInheritanceCycleAndNewParentTrust(t *testing.T) {
	store := ruleStoreFixture(t)
	cycle := true
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpoint := "https://" + r.Host
		parent := ""
		namespace := "parent"
		if r.URL.Path == "/child" {
			namespace = "child"
			parent = endpoint + "/parent"
		} else if cycle {
			parent = endpoint + "/child"
		}
		inherited := ""
		if parent != "" {
			inherited = "extends: [" + parent + "]\n"
		}
		fmt.Fprintf(w, "schema_version: 1\nnamespace: %s\nversion: 1.0.0\nupdate_url: %s%s\nmin_findo_version: 0.9.0\n%sconfig:\n  version: 1\n  rules:\n    clean:\n      query: 'rule:doc@core'\n", namespace, endpoint, r.URL.Path, inherited)
	}))
	defer server.Close()
	store.client = server.Client()
	if err := store.runCommand(context.Background(), []string{"add", server.URL + "/child", "--trust"}, io.Discard); err == nil {
		t.Fatal("inheritance cycle accepted")
	}
	if _, err := os.Stat(store.registryPath()); !os.IsNotExist(err) {
		t.Fatal("failed inheritance committed")
	}
	cycle = false
	store.input = strings.NewReader("n\n")
	var out bytes.Buffer
	if err := store.runCommand(context.Background(), []string{"add", server.URL + "/child"}, &out); err == nil {
		t.Fatal("inherited sources installed without trust")
	}
	if !strings.Contains(out.String(), "namespace: parent") || !strings.Contains(out.String(), "namespace: child") {
		t.Fatal("parents missing from trust disclosure", out.String())
	}
}

func TestRulesDirectoryLoadsAndSourcesOnlyListsURLs(t *testing.T) {
	store := ruleStoreFixture(t)
	home, _ := os.UserHomeDir()
	first := configFixture(t, home, ".config/findo/rules.d/personal.yaml", "version: 1\nrules:\n  clean:\n    query: 'rule:doc@core'\n")
	second := configFixture(t, home, ".config/findo/rules.d/team.yml", "version: 1\nnamespace: team\nrules:\n  clean:\n    query: 'rule:photo@core'\n")
	configFixture(t, home, ".config/findo/rules.d/.ignored.yaml", "not yaml: [")
	configFixture(t, home, ".config/findo/rules.d/ignored.txt", "not a config")
	configFixture(t, home, ".config/findo/rules.d/nested/ignored.yaml", "not yaml: [")
	config, err := loadConfiguration(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Files) != 2 || config.Files[0] != first || config.Files[1] != second {
		t.Fatal(config.Files)
	}
	catalog, err := newRuleCatalog(config.Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseListSearchWithRules("rule:clean@personal or rule:clean@team", catalog); err != nil {
		t.Fatal(err)
	}
	if _, err := parseListSearchWithRules("rule:clean", catalog); err == nil {
		t.Fatal("ambiguous auto-loaded rule accepted")
	}
	listing := runRuleFixture(t, store, "list")
	if !strings.Contains(listing, first) || !strings.Contains(listing, "clean@personal") || !strings.Contains(listing, second) {
		t.Fatal(listing)
	}
	installOfficialRulesFixture(t)
	sources := runRuleFixture(t, store, "sources")
	if !strings.Contains(sources, officialRulePackURL) || !strings.Contains(sources, "1.1.2") || strings.Contains(sources, "coredevice-deltas") || strings.Contains(sources, first) {
		t.Fatal(sources)
	}
	// Editing a local file is visible on the next load without an install or update.
	configFixture(t, home, ".config/findo/rules.d/personal.yaml", "version: 1\nrules:\n  changed:\n    query: 'rule:doc@core'\n")
	config, err = loadConfiguration(nil)
	if err != nil || config.RuleOrigins["changed@personal"] == "" || config.RuleOrigins["clean@personal"] != "" {
		t.Fatal("local edits not reloaded", err)
	}
}

func TestRuleUpdateSelectorsAndNamespaceEnableDisable(t *testing.T) {
	store := ruleStoreFixture(t)
	content := rulePackFixture("sample", "1.0.0", "rule:doc")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.ReplaceAll(content, []byte("https://fixture.invalid/source"), []byte("https://"+r.Host+r.URL.Path)))
	}))
	defer server.Close()
	store.client = server.Client()
	runRuleFixture(t, store, "add", server.URL)
	content = rulePackFixture("sample", "1.1.0", "rule:photo")
	runRuleFixture(t, store, "update", server.URL)
	runRuleFixture(t, store, "disable", "sample")
	registry, err := store.readRegistry()
	if err != nil || !registry.disabled("sample") || registry.Sources[0].Current.Version != "1.1.0" || len(registry.Sources[0].History) != 2 {
		t.Fatal(registry, err)
	}
	config, err := loadConfiguration(nil)
	if err != nil || config.RuleOrigins["sample-rule@sample"] != "" {
		t.Fatal("disabled namespace was loaded", err)
	}
	if listing := runRuleFixture(t, store, "sources", "--lang", "en"); !strings.Contains(listing, "Disabled") {
		t.Fatal(listing)
	}
	content = rulePackFixture("sample", "1.2.0", "rule:video")
	runRuleFixture(t, store, "update", "sample")
	registry, err = store.readRegistry()
	if err != nil || !registry.disabled("sample") || registry.Sources[0].Current.Version != "1.2.0" {
		t.Fatal("disabled subscription did not update", err)
	}
	runRuleFixture(t, store, "enable", "sample")
	config, err = loadConfiguration(nil)
	if err != nil || config.RuleOrigins["sample-rule@sample"] != "sample@1.2.0" {
		t.Fatal("enabled namespace not restored", err)
	}
	for _, args := range [][]string{{"disable", "core"}, {"disable", "absent"}, {"enable", "absent"}, {"disable", server.URL}} {
		if err := store.runCommand(context.Background(), args, io.Discard); err == nil {
			t.Fatal("invalid namespace accepted", args)
		}
	}
}
func TestLocalNamespaceEnableDisable(t *testing.T) {
	store := ruleStoreFixture(t)
	home, _ := os.UserHomeDir()
	path := configFixture(t, home, ".config/findo/rules.d/personal.yaml", "version: 1\nrules:\n  clean:\n    description: Plain local description\n    query: 'rule:doc@core'\n")
	original, _ := os.ReadFile(path)
	runRuleFixture(t, store, "disable", "personal")
	config, err := loadConfiguration(nil)
	if err != nil || config.RuleOrigins["clean@personal"] != "" {
		t.Fatal("disabled local rule loaded", err)
	}
	if listing := runRuleFixture(t, store, "list", "--lang", "en"); !strings.Contains(listing, "Disabled") || !strings.Contains(listing, "clean@personal") {
		t.Fatal("disabled local namespace not listed", listing)
	}
	runRuleFixture(t, store, "enable", "personal")
	listing := runRuleFixture(t, store, "list", "--lang", "en")
	if !strings.Contains(listing, "clean@personal") || !strings.Contains(listing, "Plain local description") {
		t.Fatal(listing)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(original, after) {
		t.Fatal("enable/disable edited user's YAML")
	}
}
func TestRuleDescriptionsUseSimpleLanguageMaps(t *testing.T) {
	store := ruleStoreFixture(t)
	installOfficialRulesFixture(t)
	english := runRuleFixture(t, store, "list", "--lang", "en")
	traditional := runRuleFixture(t, store, "list", "--lang", "zh-TW")
	if !strings.Contains(english, "Cleanup rules for macOS") || !strings.Contains(english, "Device installation delta caches grouped by app") {
		t.Fatal(english)
	}
	if !strings.Contains(traditional, "應用程式快取、日誌") || !strings.Contains(traditional, "按應用程式彙總") {
		t.Fatal(traditional)
	}
	var description ruleDescription
	if err := json.Unmarshal([]byte(`"Simple description"`), &description); err != nil || description.text() != "Simple description" {
		t.Fatal(err, description)
	}
	if err := json.Unmarshal([]byte(`{"en":42}`), &description); err == nil {
		t.Fatal("invalid translation accepted")
	}
}

func ruleSourceFixture(t *testing.T, registry rulePackRegistry, id string) rulePackSource {
	t.Helper()
	for _, source := range registry.Sources {
		if source.ID == id {
			return source
		}
	}
	t.Fatalf("missing rule source %s", id)
	return rulePackSource{}
}
