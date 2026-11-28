package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func executableRulePackFixture(t *testing.T, id, version string, roots, metadata *resolverSpec) []byte {
	t.Helper()
	root := rootSpec{Paths: []string{"~/remote-cache"}}
	if roots != nil {
		root = rootSpec{Resolver: roots, Paths: []string{"*"}}
	}
	config := configDocument{Version: 1, Rules: map[string]appPreset{
		"cache": {Sources: []sourceSpec{{Roots: root, Select: sourceSelection{Directories: selectAll}}}},
	}}
	if metadata != nil {
		name := "{meta.identity}"
		config.Classifiers = map[string]classifierSpec{
			"owner": {When: "rule:cache", Resolver: metadata, Display: displaySpec{Name: &name}},
		}
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(rulePack{SchemaVersion: 1, ID: id, Version: version,
		MinFindoVersion: "0.10.0", UpdateURL: "https://fixture.invalid/source", Config: encoded})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func seedExecutableRulePack(t *testing.T, store rulePackStore, data []byte, answers string, flags ...string) (string, error) {
	t.Helper()
	seed := filepath.Join(t.TempDir(), "remote.yaml")
	if err := os.WriteFile(seed, data, 0600); err != nil {
		t.Fatal(err)
	}
	store.input = strings.NewReader(answers)
	var out bytes.Buffer
	args := append([]string{"add", "https://fixture.invalid/source", "--file", seed}, flags...)
	err := store.runCommand(context.Background(), args, &out)
	return out.String(), err
}

func TestRemoteResolversRequireTwoConfirmations(t *testing.T) {
	for _, test := range []struct {
		name, answers string
		flags         []string
		accepted      bool
		prompts       int
	}{
		{"decline source", "n\ny\n", nil, false, 1},
		{"default source", "\ny\n", nil, false, 1},
		{"decline execution", "y\nn\n", nil, false, 2},
		{"default execution", "y\n\n", nil, false, 2},
		{"missing second answer", "y\n", nil, false, 2},
		{"accept both", "y\ny\n", nil, true, 2},
		{"trust is source only", "n\n", []string{"--trust"}, false, 1},
		{"trust plus interactive execution", "y\n", []string{"--trust"}, true, 1},
		{"execution flag alone", "", []string{"--trust-resolvers"}, false, 0},
		{"explicit flags", "", []string{"--trust", "--trust-resolvers"}, true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := ruleStoreFixture(t)
			roots := resolverHelper(t, "fixture")
			metadata := resolverHelper(t, "entry", "literal")
			data := executableRulePackFixture(t, "remote", "1.0.0", &roots, &metadata)
			output, err := seedExecutableRulePack(t, store, data, test.answers, test.flags...)
			if (err == nil) != test.accepted || strings.Count(output, "[y/N]") != test.prompts {
				t.Fatalf("accepted=%v prompts=%d: %v\n%s", test.accepted, test.prompts, err, output)
			}
			if test.prompts > 0 || test.accepted {
				for _, detail := range []string{"rule:cache@remote", "classifier:owner@remote", "sha256:", "command:", "timeout_ms:", "cwd:"} {
					if !strings.Contains(output, detail) {
						t.Fatalf("missing disclosure %q: %s", detail, output)
					}
				}
			}
			if _, err := os.Stat(filepath.Join(store.root, "objects", "roots.calls")); !os.IsNotExist(err) {
				t.Fatal("installation executed a resolver", err)
			}
			if !test.accepted {
				if _, err := os.Stat(store.registryPath()); !os.IsNotExist(err) {
					t.Fatal("declined installation changed active registry", err)
				}
				return
			}
			registry, err := store.readRegistry()
			if err != nil || len(registry.Sources) != 1 || !registry.Sources[0].Current.ResolversTrusted {
				t.Fatal(registry, err)
			}
		})
	}
}

func TestRemoteResolversRunOnlyAfterInstallationAndQuery(t *testing.T) {
	store := ruleStoreFixture(t)
	roots := resolverHelper(t, "fixture")
	metadata := resolverHelper(t, "entry", "literal")
	content := executableRulePackFixture(t, "remote", "1.0.0", &roots, &metadata)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.ReplaceAll(content, []byte("https://fixture.invalid/source"), []byte("https://"+r.Host)))
	}))
	defer server.Close()
	store.client, store.input = server.Client(), strings.NewReader("y\ny\n")
	if err := store.runCommand(context.Background(), []string{"add", server.URL}, io.Discard); err != nil {
		t.Fatal(err)
	}
	server.Close()
	if err := store.runCommand(context.Background(), []string{"list"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(store.root, "objects", "roots.calls")
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatal("install or list executed a resolver", err)
	}
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "app/data.txt", "cache")
	data, _ := json.Marshal(resolverResponse{Paths: []string{root}})
	if err := os.WriteFile(filepath.Join(store.root, "objects", "roots.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseOptions([]string{"-q", "rule:cache@remote"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	result := opts.plan.scan(context.Background())
	if result.err != nil || len(result.files) != 1 || result.files[0].path != filepath.Join(root, "app") || result.files[0].presentation.name != "Custom app" {
		t.Fatalf("remote root or metadata resolver not applied: %+v", result)
	}
	if _, err := os.Stat(calls); err != nil {
		t.Fatal("query did not run the remote resolver in its configured working directory", err)
	}
}

func TestRemoteResolverUpdatesBindConsentToSnapshot(t *testing.T) {
	store := ruleStoreFixture(t)
	roots := resolverHelper(t, "raw", `{"paths":[]}`)
	old := executableRulePackFixture(t, "remote", "1.0.0", &roots, nil)
	if _, err := seedExecutableRulePack(t, store, old, "y\ny\n"); err != nil {
		t.Fatal(err)
	}
	// An identical, approved snapshot does not ask again.
	output, err := seedExecutableRulePack(t, store, old, "n\n")
	if err != nil || strings.Contains(output, "[y/N]") {
		t.Fatal("unchanged snapshot asked again", err, output)
	}
	original, _ := os.ReadFile(store.registryPath())
	newer := executableRulePackFixture(t, "remote", "1.1.0", &roots, nil)
	store.client = &http.Client{Transport: ruleFixtureTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(newer))}, nil
	})}
	store.input = strings.NewReader("y\nn\n")
	var out bytes.Buffer
	if err := store.runCommand(context.Background(), []string{"update"}, &out); err == nil || strings.Count(out.String(), "[y/N]") != 2 {
		t.Fatal("update reused source trust for executable code", err, out.String())
	}
	if after, _ := os.ReadFile(store.registryPath()); !bytes.Equal(original, after) {
		t.Fatal("declined executable update replaced the active snapshot")
	}
	store.input = strings.NewReader("y\ny\n")
	if err := store.runCommand(context.Background(), []string{"update"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	registry, err := store.readRegistry()
	if err != nil || registry.Sources[0].Current.Version != "1.1.0" || !registry.Sources[0].Current.ResolversTrusted {
		t.Fatal(registry, err)
	}
	store.input = strings.NewReader("n\n")
	if err := store.runCommand(context.Background(), []string{"rollback", "remote", "1.0.0"}, io.Discard); err != nil {
		t.Fatal("previously approved rollback failed", err)
	}
	if err := store.runCommand(context.Background(), []string{"update", "remote", "--unpin"}, io.Discard); err != nil {
		t.Fatal("previously approved update asked again", err)
	}
}

func TestUnapprovedRemoteResolversCannotBeLoaded(t *testing.T) {
	store := ruleStoreFixture(t)
	metadata := resolverHelper(t, "entry", "literal")
	registry := rulePackRegistry{Version: 1}
	if _, err := store.stage(&registry, "https://fixture.invalid/source", executableRulePackFixture(t, "remote", "1.0.0", nil, &metadata), "remote"); err != nil {
		t.Fatal(err)
	}
	registry.Sources[0].Trusted = true
	if err := store.saveRegistry(registry); err == nil {
		t.Fatal("source trust saved a revision without execution consent")
	}
	data, _ := json.Marshal(registry)
	if err := atomicRulePackWrite(store.registryPath(), data); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfiguration(nil); err == nil || !strings.Contains(err.Error(), "resolver/hook execution has not been confirmed") {
		t.Fatal("unapproved resolver loaded", err)
	}
}

func TestOfficialExecutableSnapshotRequiresTwoConfirmations(t *testing.T) {
	store := ruleStoreFixture(t)
	roots := resolverHelper(t, "raw", `{"paths":[]}`)
	data := bytes.ReplaceAll(executableRulePackFixture(t, "official", "1.1.0", &roots, nil), []byte("https://fixture.invalid/source"), []byte(officialRulePackURL))
	store.client, store.input = officialFixtureClient(t, data, false), strings.NewReader("y\nn\n")
	var out bytes.Buffer
	if err := store.runCommand(context.Background(), []string{"update", "official"}, &out); err == nil || strings.Count(out.String(), "[y/N]") != 2 {
		t.Fatal("official executable snapshot bypassed confirmation", err, out.String())
	}
	store.input = strings.NewReader("y\ny\n")
	if err := store.runCommand(context.Background(), []string{"update", "official"}, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestInheritedResolverNeedsExecutionConsent(t *testing.T) {
	store := ruleStoreFixture(t)
	metadata := resolverHelper(t, "entry", "literal")
	parent := executableRulePackFixture(t, "parent", "1.0.0", nil, &metadata)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpoint := "https://" + r.Host
		if r.URL.Path == "/parent" {
			_, _ = w.Write(bytes.ReplaceAll(parent, []byte("https://fixture.invalid/source"), []byte(endpoint+"/parent")))
			return
		}
		var child rulePack
		_ = json.Unmarshal(rulePackFixture("child", "1.0.0", "rule:cache@parent"), &child)
		child.UpdateURL, child.Extends = endpoint+"/child", []ruleExtension{{Source: endpoint + "/parent"}}
		_ = json.NewEncoder(w).Encode(child)
	}))
	defer server.Close()
	store.client, store.input = server.Client(), strings.NewReader("y\nn\n")
	var out bytes.Buffer
	if err := store.runCommand(context.Background(), []string{"add", server.URL + "/child"}, &out); err == nil || !strings.Contains(out.String(), "classifier:owner@parent") || strings.Count(out.String(), "[y/N]") != 2 {
		t.Fatal("inherited resolver missing from confirmation", err, out.String())
	}
	if _, err := os.Stat(store.registryPath()); !os.IsNotExist(err) {
		t.Fatal("declined inherited execution changed active rules")
	}
	store.input = strings.NewReader("y\ny\n")
	if err := store.runCommand(context.Background(), []string{"add", server.URL + "/child"}, io.Discard); err != nil {
		t.Fatal(err)
	}
}
