package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func configFixture(t *testing.T, base, name, contents string) string {
	t.Helper()
	return writeFixture(t, base, name, contents).path
}
func TestSourceRulesMixFilesDirectoriesAndRootModes(t *testing.T) {
	home, root, files := queryFixture(t)
	writeFixture(t, root, "app/package.json", `{"name":"web-console"}`)
	writeFixture(t, root, "app/node_modules/lib/a.js", "dependency")
	config := configFixture(t, home, "config/rules.yaml", `version: 1
rules:
  workspace:
    sources:
      - roots: {mode: inherit}
        select:
          files: "rule:doc"
          directories: "rule:node_modules"
  cache-pdfs:
    sources:
      - roots:
          mode: replace
          paths: ["../cache"]
        select:
          files: "match:*.pdf"
  combined:
    query: "rule:workspace or rule:cache-pdfs"
  appended:
    sources:
      - roots:
          mode: append
          paths: ["../cache"]
        select:
          files: "match:*.pdf"
`)
	cached := writeFixture(t, home, "cache/cached.pdf", "cache")
	_, result := scanQueryOptions(t, root, "--rules-file", config, "-q", "rule:combined")
	assertScanPaths(t, result, []string{files["pdf"].path, cached.path, filepath.Join(root, "app/node_modules")})
	opts, result := scanQueryOptions(t, filepath.Join(home, "missing"), "--rules-file", config, "-q", "rule:cache-pdfs")
	if len(opts.ruleRoots) != 0 {
		t.Fatal("replace roots must ignore CLI roots")
	}
	assertScanPaths(t, result, []string{cached.path})
	_, result = scanQueryOptions(t, root, "--rules-file", config, "-q", "rule:appended")
	assertScanPaths(t, result, []string{files["pdf"].path, cached.path})
}
func TestNestedSourceRootsInheritAndReplace(t *testing.T) {
	home, root, files := queryFixture(t)
	cached := writeFixture(t, home, "cache/cached.pdf", "cache")
	fixed := writeFixture(t, home, "fixed/fixed.pdf", "fixed")
	config := configFixture(t, home, "rules.yaml", `version: 1
rules:
  inner:
    sources:
      - select: {files: "match:*.pdf"}
  outer:
    sources:
      - roots: {mode: replace, paths: ["cache"]}
        select: {files: "rule:inner"}
  fixed:
    sources:
      - roots: {mode: replace, paths: ["fixed"]}
        select: {files: true}
  outer-fixed:
    sources:
      - roots: {mode: replace, paths: ["cache"]}
        select: {files: "rule:fixed"}
  both:
    query: "rule:inner rule:fixed"
`)
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"rule:inner", []string{files["pdf"].path}},
		{"rule:outer", []string{cached.path}},
		{"rule:outer-fixed", []string{fixed.path}},
		{"rule:both", nil},
		{"!rule:inner", []string{files["photo"].path, files["av"].path, files["other"].path}},
	} {
		opts, result := scanQueryOptions(t, root, "--rules-file", config, "-q", test.query)
		assertScanPaths(t, result, test.want)
		for _, file := range result.files {
			if test.query == "rule:outer" {
				query, err := parseListSearchWithRules("rule:inner", opts.catalog)
				if err != nil || !query.matches(file) {
					t.Fatal("nested rule membership must persist for list filtering")
				}
			}
		}
	}
}
func TestSourceRulesSupportSingleFileAndDirectoryRoots(t *testing.T) {
	home, _, _ := queryFixture(t)
	file := writeFixture(t, home, "standalone.pdf", "pdf")
	writeFixture(t, home, "folder/child.txt", "child")
	config := configFixture(t, home, "single.yaml", `version: 1
rules:
  exact-file:
    sources:
      - roots: {mode: replace, paths: ["standalone.pdf"]}
        select: {files: true}
  exact-directory:
    sources:
      - roots: {mode: replace, paths: ["folder"]}
        select: {directories: true}
`)
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:exact-file")
	assertScanPaths(t, result, []string{file.path})
	_, result = scanQueryOptions(t, "--rules-file", config, "-q", "rule:exact-directory")
	assertScanPaths(t, result, []string{filepath.Join(home, "folder")})
}
func TestSourceCyclesAndInvalidConfiguration(t *testing.T) {
	home, root, _ := queryFixture(t)
	for _, contents := range []string{
		"version: 9\nrules: {}\n",
		"version: 1\nunknown: true\n",
		"version: 1\nrules:\n  a:\n    sources:\n      - roots: {mode: unknown}\n        select: {files: true}\n",
		"version: 1\nrules:\n  a:\n    sources:\n      - roots: {mode: inherit, paths: [cache]}\n        select: {files: true}\n",
		"version: 1\nrules:\n  a:\n    sources:\n      - select: {files: 'rule:b'}\n  b:\n    query: '!rule:a'\n",
		"version: 1\nrules:\n  a:\n    query: .pdf\n    sources:\n      - select: {files: true}\n",
		"version: 1\nrules:\n  a:\n    sources:\n      - select: {files: 3}\n",
		"version: 1\nrules:\n  a:\n    sources:\n      - select: {files: false}\n",
		"version: 1\nclassifiers:\n  custom:\n    when: type:f\n    display: {name: '{unknown.field}'}\n",
	} {
		config := configFixture(t, home, "bad.yaml", contents)
		if _, _, err := parseOptions([]string{root, "--rules-file", config}, io.Discard); err == nil {
			t.Fatalf("invalid configuration accepted:\n%s", contents)
		}
	}
}
func TestDefaultConfigurationAndExplicitOverride(t *testing.T) {
	home, root, files := queryFixture(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	configFixture(t, home, ".config/findo/rules.yaml", `version: 1
rules:
  default-docs:
    query: "rule:doc"
classifiers:
  pdf:
    display: {icon: "📄📕", name: "{entry.stem}", tip: "自定义 PDF"}
`)
	_, result := scanQueryOptions(t, root, "-q", "rule:default-docs")
	assertScanPaths(t, result, []string{files["pdf"].path})
	if result.files[0].presentation.name != "report" || result.files[0].presentation.icon != "📄📕" {
		t.Fatal("default classifier customization not applied")
	}
	override := configFixture(t, home, "override.yaml", `version: 1
rules:
  default-docs:
    override: true
    query: "rule:photo"
`)
	_, result = scanQueryOptions(t, root, "--rules-file", override, "-q", "rule:default-docs")
	assertScanPaths(t, result, []string{files["photo"].path})
}
func TestClassifiersRecognizeProjectWithoutSelectingRule(t *testing.T) {
	home, root, _ := queryFixture(t)
	writeFixture(t, root, "app/package.json", `{"name":"@team/web-console"}`)
	dependency := writeFixture(t, root, "app/node_modules/lib/code.js", "code")
	_, result := scanQueryOptions(t, root, "-type", "d", "-name", "node_modules")
	assertScanPaths(t, result, []string{filepath.Dir(filepath.Dir(dependency.path))})
	view := result.files[0].presentation
	if view.name != "@team/web-console" || view.icon != "📦" || !containsString(view.badges, "rebuildable") {
		t.Fatalf("project display missing: %+v", view)
	}
	config := configFixture(t, home, "scope.yaml", `version: 1
rules:
  fixed-projects:
    sources:
      - roots: {mode: replace, paths: ["Downloads"]}
        select: {directories: "match:*/node_modules"}
`)
	_, result = scanQueryOptions(t, "--rules-file", config, "-q", "rule:fixed-projects")
	if len(result.files) != 1 || result.files[0].presentation.name != "@team/web-console" {
		t.Fatalf("generic fixed source must recognize projects: %+v", result)
	}
}
func TestConfigurationDoesNotCreateOutputDirectories(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	root := filepath.Dir(writeFixture(t, home, "Downloads/photo.jpg", "photo").path)
	var ignored strings.Builder
	if err := Run([]string{root, "-q", "rule:photo", "--explain"}, &ignored); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config/findo")); !os.IsNotExist(err) {
		t.Fatal("read-only query created user config")
	}
	opts, _, err := parseOptions([]string{root}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if result := opts.plan.scan(context.Background()); result.err != nil {
		t.Fatal(result.err)
	}
}

func TestDirectorySourceIsAWholeRootResource(t *testing.T) {
	home, _, _ := queryFixture(t)
	writeFixture(t, home, "cache/top.bin", "1234567890")
	writeFixture(t, home, "cache/child/small.bin", "1")
	path := configFixture(t, home, "root-unit.yaml", `version: 1
rules:
  cache-unit:
    sources:
      - roots: {mode: replace, paths: ["cache"]}
        select: {directories: true}
`)
	_, result := scanQueryOptions(t, "--rules-file", path, "-q", "rule:cache-unit size:-5c")
	assertScanPaths(t, result, nil)
	_, result = scanQueryOptions(t, "--rules-file", path, "-q", "rule:cache-unit")
	assertScanPaths(t, result, []string{filepath.Join(home, "cache")})
	if result.bytes != 11 {
		t.Fatal("directory resource must measure its whole subtree once")
	}
}
func TestShippedExampleConfiguration(t *testing.T) {
	home, root, files := queryFixture(t)
	opts, result := scanQueryOptions(t, root, "--rules-file", filepath.Join("..", "..", "examples", "findo-rules.yaml"), "-q", "rule:review")
	assertScanPaths(t, result, []string{files["pdf"].path, files["photo"].path, files["wvideo"].path})
	var output strings.Builder
	if err := opts.plan.explain(&output); err != nil || !strings.Contains(output.String(), "Profiles") {
		t.Fatalf("example explanation failed: %s %v", output.String(), err)
	}
	_ = home
}
