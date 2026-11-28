package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run the test executable itself as a portable external resolver. The fixture
// files deliberately use relative paths to verify the configured working dir.
func TestRuleResolverProcess(t *testing.T) {
	index := -1
	for i, arg := range os.Args {
		if arg == "--findo-resolver-helper" {
			index = i
			break
		}
	}
	if index < 0 {
		return
	}
	var request resolverRequest
	if err := json.NewDecoder(os.Stdin).Decode(&request); err != nil || request.Version != 1 {
		os.Exit(2)
	}
	args := os.Args[index+1:]
	switch args[0] {
	case "fixture":
		file, err := os.OpenFile(request.Operation+".calls", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(3)
		}
		fmt.Fprintln(file, request.Operation)
		_ = file.Close()
		data, err := os.ReadFile(request.Operation + ".json")
		if err != nil {
			os.Exit(4)
		}
		fmt.Print(string(data))
	case "raw":
		fmt.Print(args[1])
	case "sleep":
		time.Sleep(time.Minute)
	case "flood":
		fmt.Print(strings.Repeat("x", resolverOutputLimit+1))
	case "fail":
		fmt.Fprint(os.Stderr, "lookup failed")
		os.Exit(5)
	case "entry":
		if request.Entry == nil {
			os.Exit(6)
		}
		_ = json.NewEncoder(os.Stdout).Encode(resolverResponse{Values: map[string]string{
			"identity": "Custom " + request.Entry.Name,
			"evidence": request.Entry.Type + ":" + request.Entry.Path,
			"argument": args[1],
		}})
	}
	os.Exit(0)
}

func resolverHelper(t *testing.T, args ...string) resolverSpec {
	t.Helper()
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return resolverSpec{Command: append([]string{executable, "-test.run=^TestRuleResolverProcess$", "--", "--findo-resolver-helper"}, args...)}
}

func TestRuleResolverProtocolAndFailures(t *testing.T) {
	for _, test := range []struct {
		name, operation, mode, payload, want string
	}{
		{"empty roots", "roots", "raw", `{"paths":[]}`, ""},
		{"empty metadata", "metadata", "raw", `{"values":{}}`, ""},
		{"relative root", "roots", "raw", `{"paths":["relative"]}`, "绝对路径"},
		{"nul root", "roots", "raw", `{"paths":["/tmp/\u0000"]}`, "NUL"},
		{"missing paths", "roots", "raw", `{}`, "paths"},
		{"null", "roots", "raw", `null`, "paths"},
		{"wrong operation", "metadata", "raw", `{"paths":[]}`, "values"},
		{"invalid key", "metadata", "raw", `{"values":{"a.b":"x"}}`, "metadata"},
		{"non-string value", "metadata", "raw", `{"values":{"a":123}}`, "JSON"},
		{"trailing output", "roots", "raw", `{"paths":[]} {}`, "单个"},
		{"unknown field", "roots", "raw", `{"paths":[],"typo":true}`, "unknown field"},
		{"invalid json", "roots", "raw", `not json`, "JSON"},
		{"exit status", "roots", "fail", "", "lookup failed"},
		{"output bound", "roots", "flood", "", "1 MiB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec := resolverHelper(t, test.mode, test.payload)
			_, err := spec.run(context.Background(), resolverRequest{Operation: test.operation})
			if test.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want %q", err, test.want)
			}
		})
	}
	for _, canceled := range []bool{false, true} {
		spec := resolverHelper(t, "sleep")
		spec.TimeoutMS = 30
		ctx, cancel := context.WithCancel(context.Background())
		if canceled {
			cancel()
		}
		_, err := spec.run(ctx, resolverRequest{Operation: "roots"})
		cancel()
		want := context.DeadlineExceeded
		if canceled {
			want = context.Canceled
		}
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	}
}

func resolverConfig(t *testing.T, home string, roots, metadata resolverSpec, mode string) string {
	t.Helper()
	document := map[string]any{
		"version": 1,
		"rules": map[string]any{"dynamic": map[string]any{"sources": []any{
			map[string]any{"roots": map[string]any{"mode": mode, "resolver": roots, "paths": []string{"*"}}, "select": map[string]any{"directories": true}},
		}}},
		"classifiers": map[string]any{"dynamic-label": map[string]any{
			"when": "rule:dynamic", "resolver": metadata,
			"display": map[string]any{"name": "{meta.identity}", "fallback": "{entry.name}", "tip": "{meta.evidence}"},
		}},
	}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return configFixture(t, home, "config/rules.json", string(data))
}

func writeResolverRoots(t *testing.T, home string, paths ...string) {
	t.Helper()
	data, _ := json.Marshal(resolverResponse{Paths: paths})
	writeFixture(t, home, "config/roots.json", string(data))
}

func TestProgrammableRulesScanAndRefresh(t *testing.T) {
	home, _, _ := queryFixture(t)
	first := filepath.Dir(writeFixture(t, home, "cache [literal]/one/data.bin", "first").path)
	second := filepath.Dir(writeFixture(t, home, "other/two/data.bin", "second").path)
	writeResolverRoots(t, home, filepath.Dir(first))
	config := resolverConfig(t, home, resolverHelper(t, "fixture"), resolverHelper(t, "entry", "$(not-a-shell)"), "replace")
	opts, result := scanQueryOptions(t, filepath.Join(home, "missing"), "--rules-file", config, "-q", "rule:dynamic")
	assertScanPaths(t, result, []string{first})
	view := result.files[0].presentation
	if view.name != "Custom one" || view.metadata["argument"] != "$(not-a-shell)" || view.tip != "directory:"+first {
		t.Fatalf("external metadata not rendered: %+v", view)
	}
	if result.files[0].name != "one" || result.files[0].path != first {
		t.Fatal("resolver changed operation path or filename")
	}
	// Initial planning, scanning, and annotation share one root snapshot.
	data, err := os.ReadFile(filepath.Join(home, "config/roots.calls"))
	if err != nil || strings.Count(string(data), "roots\n") != 1 {
		t.Fatalf("unexpected calls: %q, %v", data, err)
	}
	writeResolverRoots(t, home, filepath.Dir(second))
	result = opts.plan.scan(context.Background())
	assertScanPaths(t, result, []string{second})
	if result.files[0].presentation.name != "Custom two" {
		t.Fatalf("metadata not refreshed: %+v", result.files[0].presentation)
	}
}

func TestUnusedResolverAndMetadataFailure(t *testing.T) {
	home, root, files := queryFixture(t)
	config := resolverConfig(t, home, resolverHelper(t, "fail"), resolverHelper(t, "fail"), "replace")
	// Neither listing rules nor querying an unrelated rule executes this hook.
	if err := Run([]string{"rule", "list", "--rules-file", config}, io.Discard); err != nil {
		t.Fatal(err)
	}
	_, result := scanQueryOptions(t, root, "--rules-file", config, "-q", "rule:doc")
	assertScanPaths(t, result, []string{files["pdf"].path})
	if _, _, err := parseOptions([]string{"--rules-file", config, "-q", "rule:dynamic"}, io.Discard); err == nil {
		t.Fatal("root resolver failure must not fall back to input roots")
	}
	cache := filepath.Dir(writeFixture(t, home, "caches/unknown/data", "data").path)
	writeResolverRoots(t, home, filepath.Dir(cache))
	config = resolverConfig(t, home, resolverHelper(t, "fixture"), resolverHelper(t, "fail"), "replace")
	_, result = scanQueryOptions(t, "--rules-file", config, "-q", "rule:dynamic")
	assertScanPaths(t, result, []string{cache})
	view := result.files[0].presentation
	if view.name != "unknown" || !strings.Contains(view.tip, "lookup failed") {
		t.Fatalf("metadata failure must preserve entry and disclose failure: %+v", view)
	}
}

func TestDynamicSourcesAppendAndNegation(t *testing.T) {
	home, root, files := queryFixture(t)
	cache := filepath.Dir(writeFixture(t, root, "caches/app/data", "cache").path)
	writeResolverRoots(t, home, filepath.Dir(cache))
	config := resolverConfig(t, home, resolverHelper(t, "fixture"), resolverHelper(t, "entry", "literal"), "append")
	_, result := scanQueryOptions(t, root, "--rules-file", config, "-q", "rule:dynamic")
	assertScanPaths(t, result, []string{root})
	config = resolverConfig(t, home, resolverHelper(t, "fixture"), resolverHelper(t, "entry", "literal"), "replace")
	_, result = scanQueryOptions(t, root, "--rules-file", config, "-type", "d", "-name", "app", "-q", "!rule:dynamic")
	assertScanPaths(t, result, nil)
	// Ordinary files are still available under the negated directory rule.
	_, result = scanQueryOptions(t, root, "--rules-file", config, "-q", "!rule:dynamic")
	assertScanPaths(t, result, []string{files["pdf"].path, files["photo"].path, files["av"].path, files["other"].path, filepath.Join(cache, "data")})
}

func TestResolverConfigurationValidation(t *testing.T) {
	for _, roots := range []string{
		`{resolver: {command: []}}`,
		`{resolver: {command: [echo], timeout_ms: -1}}`,
		`{resolver: {command: [echo], timeout_ms: 60001}}`,
		`{resolver: {command: echo}}`,
		`{resolver: {command: [echo], typo: 1}}`,
		`{mode: inherit, resolver: {command: [echo]}}`,
		`{resolver: {command: [echo]}, paths: [../outside]}`,
		`{resolver: {command: [echo]}, paths: [/absolute]}`,
	} {
		config := "version: 1\nrules:\n  x:\n    sources:\n      - roots: " + roots + "\n        select: {files: true}\n"
		if _, _, err := decodeConfig([]byte(config), t.TempDir()); err == nil {
			t.Fatalf("invalid resolver config accepted: %s", roots)
		}
	}
}

func TestDynamicRootsSkipInaccessibleEntries(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission checks")
	}
	home, _, _ := queryFixture(t)
	allowed := filepath.Dir(writeFixture(t, home, "caches/readable/data", "data").path)
	protected := filepath.Dir(writeFixture(t, home, "protected/target/data", "private").path)
	if err := os.Symlink(protected, filepath.Join(home, "caches/blocked")); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(protected)
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
	writeResolverRoots(t, home, filepath.Dir(allowed))
	config := resolverConfig(t, home, resolverHelper(t, "fixture"), resolverHelper(t, "entry", "literal"), "replace")
	opts, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:dynamic")
	if result.err != nil || len(result.files) != 1 || result.files[0].path != allowed {
		t.Fatalf("inaccessible entry interrupted readable roots: %+v", result)
	}
	if result.skipped != 1 || !os.IsPermission(result.firstErr) {
		t.Fatalf("inaccessible dynamic root was not reported: %+v", result)
	}
	var explanation strings.Builder
	if err := opts.plan.explain(&explanation); err != nil || !strings.Contains(explanation.String(), protected) {
		t.Fatalf("explain must disclose inaccessible roots: %v %s", err, explanation.String())
	}
}
