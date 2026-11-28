package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The macOS cache pack keeps its own namespace when inherited by official:
// aggregation rows stay navigation, and their members are the cleanable units.
func TestMacosCachesPackMembers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{
		"Library/Caches/Google/Chrome/Default",
		"Library/Caches/Google/Chrome/System Profile",
		"Library/Caches/com.microsoft.VSCode/fsCachedData",
		"Library/Logs/Foo",
		"Library/Logs/DiagnosticReports",
	} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "Library/Logs/DiagnosticReports/a.ips"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, file, _, _ := runtime.Caller(0)
	pack := filepath.Join(filepath.Dir(file), "..", "..", "rules", "macos-caches.yaml")

	t.Run("aggregate members are profiles", func(t *testing.T) {
		_, result := scanQueryOptions(t, "--rules-file", pack, "-q", "rule:chrome-cache@macos")
		if len(result.files) != 2 {
			t.Fatalf("want 2 profile members, got %d", len(result.files))
		}
		for _, member := range result.files {
			if !member.isDirectory() {
				t.Fatalf("profile member is not a directory: %s", member.path)
			}
			if len(member.treeMatches) != 1 || member.treeMatches[0].Node != "chrome-cache.entries@macos" {
				t.Fatalf("unexpected tree match: %v", member.treeMatches)
			}
			if !containsString(member.presentation.labels, "cleanable") {
				t.Fatalf("missing cleanable label: %v", member.presentation.labels)
			}
		}
	})

	t.Run("single cache keeps the directory itself", func(t *testing.T) {
		_, result := scanQueryOptions(t, "--rules-file", pack, "-q", "rule:vscode-cache@macos")
		if len(result.files) != 1 || !result.files[0].isDirectory() {
			t.Fatalf("want the cache directory itself, got %v", result.files)
		}
	})

	t.Run("logs split into app logs and crash reports", func(t *testing.T) {
		_, result := scanQueryOptions(t, "--rules-file", pack, "-q", "rule:logs@macos")
		seen := map[string]string{}
		for _, member := range result.files {
			if len(member.treeMatches) != 1 {
				t.Fatalf("unexpected tree matches: %v", member.treeMatches)
			}
			seen[member.treeMatches[0].Node] = member.path
		}
		if _, ok := seen["logs.app_logs.entries@macos"]; !ok {
			t.Fatalf("missing app log member: %v", seen)
		}
		if _, ok := seen["logs.crash_reports.entries@macos"]; !ok {
			t.Fatalf("missing crash report member: %v", seen)
		}
	})
}
