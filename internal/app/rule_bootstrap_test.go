package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type ruleFixtureTransport func(*http.Request) (*http.Response, error)

func (transport ruleFixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}
func officialFixtureData(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(officialRulePackFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func officialFixtureClient(data []byte, offline bool) *http.Client {
	return &http.Client{Transport: ruleFixtureTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != officialRulePackURL {
			return nil, fmt.Errorf("unexpected source %s", request.URL)
		}
		if offline {
			return nil, fmt.Errorf("offline")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)), Header: http.Header{}}, nil
	})}
}
func TestOfficialRulesAreTrustedWithoutPrompt(t *testing.T) {
	previousLanguage := language()
	defer func() { _ = setLanguage(previousLanguage) }()
	for _, arguments := range [][]string{{"update"}, {"update", "official"}, {"update", officialRulePackURL}, {"add", officialRulePackURL}, {"add", officialRulePackURL, "--file", officialRulePackFixture(t)}} {
		t.Run(strings.Join(arguments[:1], " ")+fmt.Sprint(len(arguments)), func(t *testing.T) {
			store := ruleStoreFixture(t)
			store.client = officialFixtureClient(officialFixtureData(t), false)
			store.input = strings.NewReader("n\n")
			var output bytes.Buffer
			if err := store.runCommand(context.Background(), arguments, &output); err != nil {
				t.Fatal(err, output.String())
			}
			if strings.Contains(output.String(), "[y/N]") || strings.Contains(output.String(), "update_url:") {
				t.Fatal("official source displayed trust disclosure", output.String())
			}
			registry, err := store.readRegistry()
			if err != nil || len(registry.Sources) != 1 || !registry.Sources[0].Trusted {
				t.Fatal(registry, err)
			}
		})
	}
}
func TestOfficialNamespaceCannotGrantTrustToOtherURLs(t *testing.T) {
	cases := []struct{ name, sourceURL, updateURL string }{
		{"other source", "https://example.com/official.yaml", officialRulePackURL},
		{"changed update URL", officialRulePackURL, "https://example.com/official.yaml"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := ruleStoreFixture(t)
			store.input = strings.NewReader("n\n")
			data := bytes.ReplaceAll(officialFixtureData(t), []byte(officialRulePackURL), []byte(test.updateURL))
			path := filepath.Join(t.TempDir(), "official.yaml")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			if err := store.runCommand(context.Background(), []string{"add", test.sourceURL, "--file", path}, &output); err == nil {
				t.Fatal("other URL was implicitly trusted")
			}
			if !strings.Contains(output.String(), "[y/N]") {
				t.Fatal(output.String())
			}
			if _, err := os.Stat(store.registryPath()); !os.IsNotExist(err) {
				t.Fatal("untrusted source was installed")
			}
		})
	}
}
func TestInstallerRefreshesOfficialWithOfflineFallback(t *testing.T) {
	for _, offline := range []bool{false, true} {
		t.Run(fmt.Sprint(offline), func(t *testing.T) {
			store := ruleStoreFixture(t)
			seed := officialFixtureData(t)
			old, err := os.ReadFile(filepath.Join(filepath.Dir(officialRulePackFixture(t)), "../internal/app/testdata/official-1.0.0.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			registry := rulePackRegistry{Version: 1}
			if _, err := store.stage(&registry, officialRulePackURL, old, "official"); err != nil {
				t.Fatal(err)
			}
			registry.Sources[0].Trusted = true
			home, _ := os.UserHomeDir()
			configFixture(t, home, ".config/findo/rules.d/personal.yaml", "version: 1\nrules:\n  legacy:\n    query: rule:dev-cache@core\n")
			if err := store.saveRegistry(registry); err != nil {
				t.Fatal("cached 1.0.0 no longer works offline", err)
			}
			// A newer online release must win over the installer's seed.
			online := bytes.Replace(seed, []byte("version: 1.0.1\n"), []byte("version: 1.0.2\n"), 1)
			store.client = officialFixtureClient(online, offline)
			store.input = strings.NewReader("n\n")
			var output bytes.Buffer
			if err := store.runCommand(context.Background(), []string{"update", "official", "--file", officialRulePackFixture(t)}, &output); err != nil {
				t.Fatal(err, output.String())
			}
			registry, err = store.readRegistry()
			if err != nil {
				t.Fatal(err)
			}
			want := "1.0.2"
			if offline {
				want = "1.0.1"
			}
			if registry.Sources[0].Current.Version != want || len(registry.Sources[0].History) != 2 {
				t.Fatal(registry)
			}
			configuration, err := loadConfiguration(nil)
			if err != nil {
				t.Fatal(err)
			}
			if configuration.RuleOrigins["dev-cache@official"] != "official@"+want || configuration.RuleOrigins["dev-cache"] != "" {
				t.Fatal("cleanup group is not owned by official", configuration.RuleOrigins)
			}
			catalog, err := newRuleCatalog(configuration.Presets)
			if err != nil {
				t.Fatal(err)
			}
			for _, query := range []string{"rule:cleanup", "rule:dev-cache", "rule:dev-cache@core", "rule:dev-dependencies@core"} {
				if _, err := parseListSearchWithRules(query, catalog); err != nil {
					t.Fatal(query, err)
				}
			}
			if strings.Contains(output.String(), "[y/N]") {
				t.Fatal(output.String())
			}
		})
	}
}
func TestInstallerKeepsNewerCachedAndPinnedOfficialRules(t *testing.T) {
	store := ruleStoreFixture(t)
	newest := bytes.Replace(officialFixtureData(t), []byte("version: 1.0.1\n"), []byte("version: 1.0.2\n"), 1)
	store.client = officialFixtureClient(newest, false)
	if err := store.runCommand(context.Background(), []string{"update", "official"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	store.client = officialFixtureClient(nil, true)
	if err := store.runCommand(context.Background(), []string{"update", "official", "--file", officialRulePackFixture(t)}, io.Discard); err != nil {
		t.Fatal(err)
	}
	registry, err := store.readRegistry()
	if err != nil || registry.Sources[0].Current.Version != "1.0.2" {
		t.Fatal(registry, err)
	}
	if err := store.runCommand(context.Background(), []string{"rollback", "official", "1.0.2"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := store.runCommand(context.Background(), []string{"update", "official", "--file", officialRulePackFixture(t)}, io.Discard); err != nil {
		t.Fatal(err)
	}
	registry, err = store.readRegistry()
	if err != nil || !registry.Sources[0].Pinned || registry.Sources[0].Current.Version != "1.0.2" {
		t.Fatal(registry, err)
	}
}

func TestOfficialInstallerInitializesOfflineWithoutTrustPrompt(t *testing.T) {
	store := ruleStoreFixture(t)
	store.client = officialFixtureClient(nil, true)
	store.input = strings.NewReader("n\n")
	var output bytes.Buffer
	if err := store.runCommand(context.Background(), []string{"update", "official", "--file", officialRulePackFixture(t)}, &output); err != nil {
		t.Fatal(err)
	}
	registry, err := store.readRegistry()
	if err != nil || len(registry.Sources) != 1 || !registry.Sources[0].Trusted || registry.Sources[0].Current.Version != "1.0.1" {
		t.Fatal(registry, err)
	}
	if strings.Contains(output.String(), "[y/N]") {
		t.Fatal(output.String())
	}
}
func TestOfficialDefaultTrustDoesNotCoverExternalParents(t *testing.T) {
	store := ruleStoreFixture(t)
	parentURL := "https://example.com/base.yaml"
	parent := rulePackFixture("base", "1.0.0", "rule:doc@core")
	store.client = &http.Client{Transport: ruleFixtureTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.String() != parentURL {
			return nil, fmt.Errorf("unexpected parent %s", request.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(parent)), Header: http.Header{}}, nil
	})}
	path := filepath.Join(t.TempDir(), "official.yaml")
	data := append([]byte(fmt.Sprintf("extends: [%q]\n", parentURL)), officialFixtureData(t)...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	store.input = strings.NewReader("n\n")
	var output bytes.Buffer
	if err := store.runCommand(context.Background(), []string{"add", officialRulePackURL, "--file", path}, &output); err == nil {
		t.Fatal("external parent implicitly trusted")
	}
	if !strings.Contains(output.String(), "namespace: base") || strings.Contains(output.String(), "namespace: official") {
		t.Fatal(output.String())
	}
	if _, err := os.Stat(store.registryPath()); !os.IsNotExist(err) {
		t.Fatal("declined parent was installed")
	}
}
