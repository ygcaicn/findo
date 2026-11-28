package app

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseOptionsInterspersedAndRepeatedQueries(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	opts, done, err := parseOptions([]string{root, "-q", ".mp4 or .zip", "--query", "!backup"}, io.Discard)
	if err != nil || done || opts.root != root || opts.query != "((.mp4 or .zip) (!backup)) !Library/CloudStorage" {
		t.Fatalf("opts=%+v done=%v err=%v", opts, done, err)
	}
}

func TestAutoRefreshOptionDefaultsOffAndAcceptsBooleanValues(t *testing.T) {
	root := t.TempDir()
	for _, test := range []struct {
		args []string
		want bool
	}{
		{args: []string{root}},
		{args: []string{root, "--auto-refresh"}, want: true},
		{args: []string{"--auto-refresh=true", root, "-name", "*.txt"}, want: true},
		{args: []string{root, "--auto-refresh=false"}},
		{args: []string{root, "--auto-refresh", "--auto-refresh=false"}},
		{args: []string{root, "-name", "--auto-refresh"}},
	} {
		opts, done, err := parseOptions(test.args, io.Discard)
		if err != nil || done || opts.autoRefresh != test.want {
			t.Fatalf("%v: autoRefresh=%v done=%v err=%v", test.args, opts.autoRefresh, done, err)
		}
	}
	if _, _, err := parseOptions([]string{root, "--auto-refresh=invalid"}, io.Discard); err == nil {
		t.Fatal("invalid boolean accepted")
	}
}

func TestParseOptionsRejectsBadInput(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := writeFixture(t, root, "file.txt", "test")
	for _, args := range [][]string{
		{file.path}, {filepath.Join(root, "missing")}, {root, ""},
		{root, "--unknown"}, {root, "--include", "../zip"}, {root, "--include", ""},
	} {
		if _, _, err := parseOptions(args, io.Discard); err == nil {
			t.Errorf("expected error for %v", args)
		}
	}
}

func TestHelpAndVersionDoNotNeedDirectory(t *testing.T) {
	for _, flag := range []string{"--help", "-h", "--version", "-v"} {
		var output bytes.Buffer
		_, done, err := parseOptions([]string{flag}, &output)
		if err != nil || !done || output.Len() == 0 {
			t.Fatalf("%s: done = %v, err = %v, output = %q", flag, done, err, output.String())
		}
	}
}

func TestRuleFlagAndListingNames(t *testing.T) {
	var output bytes.Buffer
	if _, done, err := parseOptions([]string{"--list-rules"}, &output); err != nil || !done || !strings.Contains(output.String(), "venv") {
		t.Fatalf("rule listing failed: %s %v", output.String(), err)
	}
	if _, _, err := parseOptions([]string{"--app", "node_modules"}, io.Discard); err == nil {
		t.Fatal("the renamed interface must use --rule")
	}
}

func TestRootSymlinkResolved(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	opts, _, err := parseOptions([]string{link}, io.Discard)
	if err != nil || opts.root != root {
		t.Fatalf("opts = %+v, err = %v", opts, err)
	}
}

func TestRemovedFilterFlagsAreRejected(t *testing.T) {
	for _, flag := range []string{"--include", "--exclude", "--type", "-x", "--rule"} {
		if _, _, err := parseOptions([]string{t.TempDir(), flag, "mp4"}, io.Discard); err == nil {
			t.Errorf("removed flag %s accepted", flag)
		}
	}
}

func TestMain(m *testing.M) {
	original, exists := os.LookupEnv("FINDO_LANG")
	_ = os.Setenv("FINDO_LANG", "zh-CN")
	result := m.Run()
	if exists {
		_ = os.Setenv("FINDO_LANG", original)
	} else {
		_ = os.Unsetenv("FINDO_LANG")
	}
	os.Exit(result)
}
