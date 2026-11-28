package app

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func pythonLabelsFixture(t *testing.T) (string, []string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "project/pyproject.toml", "[project]\nname='python-app'\n")
	writeFixture(t, root, "project/source.py", "source")
	writeFixture(t, root, "project/config.txt", "configuration")
	cache := writeFixture(t, root, "project/src/__pycache__/source.pyc", "cache")
	build := writeFixture(t, root, "project/build/lib/module.py", "generated")
	dist := writeFixture(t, root, "project/dist/app.whl", "distribution")
	env := writeFixture(t, root, "project/.venv/pyvenv.cfg", "environment")
	bytecode := writeFixture(t, root, "project/loose.pyo", "bytecode")
	writeFixture(t, root, "unrelated/build/keep.py", "source")
	writeFixture(t, root, "unrelated/dist/keep.txt", "source")
	return root, []string{filepath.Dir(cache.path), filepath.Dir(filepath.Dir(build.path)), filepath.Dir(dist.path), filepath.Dir(env.path), bytecode.path}
}
func TestPythonRulesAndCleanableLabels(t *testing.T) {
	root, want := pythonLabelsFixture(t)
	for _, prefix := range []string{"label:cleanable", "lable:cleanable", "label:可清理"} {
		_, result := scanQueryOptions(t, root, "-q", "rule:python "+prefix)
		assertScanPaths(t, result, want)
		for _, file := range result.files {
			if !containsString(file.presentation.labels, "python") || !containsString(file.presentation.labels, "cleanable") {
				t.Fatalf("Python labels missing: %+v", file.presentation)
			}
		}
	}
	_, result := scanQueryOptions(t, root, "-q", "rule:python label:cache")
	assertScanPaths(t, result, []string{want[0], want[4]})
	_, result = scanQueryOptions(t, root, "-q", "rule:python label:environment")
	assertScanPaths(t, result, []string{want[3]})
	_, result = scanQueryOptions(t, root, "-q", "rule:python label:build")
	assertScanPaths(t, result, []string{want[1], want[2]})
	_, result = scanQueryOptions(t, root, "-q", "rule:python !label:cleanable")
	assertScanPaths(t, result, nil)
}
func TestLabelsWorkForStartupRulesAndListSnapshots(t *testing.T) {
	root, _ := pythonLabelsFixture(t)
	config := configFixture(t, t.TempDir(), "rules.yaml", "version: 1\nrules:\n  clean-python:\n    query: 'rule:python label:cache'\n")
	opts, result := scanQueryOptions(t, root, "--rules-file", config, "-q", "rule:clean-python")
	if len(result.files) != 2 {
		t.Fatal("label-dependent nested rule did not filter at startup")
	}
	query, err := parseListSearchWithRules("rule:clean-python label:rebuildable", opts.catalog)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range result.files {
		if !query.matches(file) {
			t.Fatal("list matching must reuse classified label snapshots")
		}
	}
	native, nativeResult := scanQueryOptions(t, root, "--rules-file", config, "-name", "*", "-q", "rule:clean-python")
	if nativeResult.err != nil || len(nativeResult.files) != len(result.files) {
		t.Fatal("native backend lost label-dependent matches")
	}
	_ = native
}
func TestCustomLabelsAndLabelCycleValidation(t *testing.T) {
	home, root, files := queryFixture(t)
	config := configFixture(t, home, "labels.yaml", "version: 1\nclassifiers:\n  photos:\n    when: 'rule:photo'\n    labels: ['review', '可清理']\n")
	_, result := scanQueryOptions(t, root, "--rules-file", config, "-q", "rule:photo label:review label:cleanable")
	assertScanPaths(t, result, []string{files["photo"].path})
	for _, condition := range []string{"label:cleanable", "rule:label-rule"} {
		content := "version: 1\nrules:\n  label-rule:\n    query: 'rule:photo label:cleanable'\nclassifiers:\n  recursive:\n    when: '" + condition + "'\n    labels: ['cleanable']\n"
		config = configFixture(t, home, "invalid-labels.yaml", content)
		if _, _, err := parseOptions([]string{root, "--rules-file", config}, io.Discard); err == nil || !strings.Contains(err.Error(), "label:") {
			t.Fatalf("recursive label classification accepted: %v", err)
		}
	}
}
func TestCleanableSemanticsAreIndependentOfHiddenBadges(t *testing.T) {
	root, _ := pythonLabelsFixture(t)
	config := configFixture(t, t.TempDir(), "hide.yaml", "version: 1\nclassifiers:\n  python-cache:\n    display: {badges: []}\n")
	opts, _, err := parseOptions([]string{root, "--rules-file", config, "-q", "rule:python-cache label:cleanable"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	result := opts.plan.scan(context.Background())
	if result.err != nil || len(result.files) != 1 {
		t.Fatal("hiding an icon must not remove semantic labels")
	}
	if len(result.files[0].presentation.badges) != 0 {
		t.Fatal("badge should be hidden")
	}
}
