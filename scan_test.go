package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func writeFixture(t *testing.T, root, name, contents string) fileEntry {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fileEntry{path: path, name: info.Name(), size: info.Size(), modified: info.ModTime(), info: info}
}

func TestScanRecursiveFilterAndSymlinks(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "large.MP4", "12345")
	writeFixture(t, root, "nested/small.mp4", "12")
	writeFixture(t, root, ".hidden/clip.mp4", "1")
	writeFixture(t, root, "ignored.txt", "abcdef")
	outside := t.TempDir()
	target := writeFixture(t, outside, "outside.mp4", "outside")
	if err := os.Symlink(target.path, filepath.Join(root, "link.mp4")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linked-directory")); err != nil {
		t.Fatal(err)
	}
	result := scanDirectory(context.Background(), root, fileFilter{include: typeFilter{"mp4"}})
	if result.err != nil || result.skipped != 0 || len(result.files) != 3 || result.bytes != 8 {
		t.Fatalf("unexpected scan: %+v", result)
	}
	sortFiles(result.files, sizeDescending)
	if got := []int64{result.files[0].size, result.files[1].size, result.files[2].size}; !reflect.DeepEqual(got, []int64{5, 2, 1}) {
		t.Fatalf("sizes = %v", got)
	}
}

func TestScanUnfilteredIncludesExtensionlessFiles(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "LICENSE", "text")
	writeFixture(t, root, "empty", "")
	result := scanDirectory(context.Background(), root, fileFilter{})
	if result.err != nil || len(result.files) != 2 || result.bytes != 4 {
		t.Fatalf("unexpected scan: %+v", result)
	}
}

func TestScanCancellationAndMissingRoot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := scanDirectory(ctx, t.TempDir(), fileFilter{}); !errors.Is(result.err, context.Canceled) {
		t.Fatalf("wanted cancellation, got %v", result.err)
	}
	if result := scanDirectory(context.Background(), filepath.Join(t.TempDir(), "missing"), fileFilter{}); result.err == nil {
		t.Fatal("missing root should fail")
	}
}

func TestScanSkipsUnreadableSubdirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission checks")
	}
	root := t.TempDir()
	writeFixture(t, root, "visible.txt", "ok")
	private := filepath.Join(root, "private")
	writeFixture(t, private, "hidden.txt", "secret")
	if err := os.Chmod(private, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(private, 0o700) })
	result := scanDirectory(context.Background(), root, fileFilter{})
	if result.err != nil || result.skipped != 1 || result.firstErr == nil || len(result.files) != 1 {
		t.Fatalf("unexpected scan: %+v", result)
	}
}

func TestTypeFilters(t *testing.T) {
	types, err := parseTypes([]string{".MP4", "*.zip", "tar.gz", "mp4"})
	if err != nil || !reflect.DeepEqual(types, typeFilter{"mp4", "zip", "tar.gz"}) {
		t.Fatalf("types = %v, err = %v", types, err)
	}
	for name, want := range map[string]bool{
		"movie.Mp4": true, "archive.tar.gz": true, "archive.ZIP": true,
		"notmp4": false, "movie.mp4.bak": false, "archive.gz": false,
	} {
		if got := types.matches(name); got != want {
			t.Errorf("matches(%q) = %v", name, got)
		}
	}
	for _, invalid := range []string{"", ".", "../mp4", "mp4/", "a b", "**.zip"} {
		if _, err := parseTypes([]string{invalid}); err == nil {
			t.Errorf("expected error for %q", invalid)
		}
	}
}

func TestSortModesWithStableTies(t *testing.T) {
	files := []fileEntry{
		{path: "/b/a", name: "a", size: 4, modified: time.Unix(1, 0)},
		{path: "/a/a", name: "a", size: 4, modified: time.Unix(1, 0)},
		{path: "/c/Z", name: "Z", size: 8, modified: time.Unix(2, 0)},
	}
	for mode, want := range map[sortMode][]string{
		sizeDescending:     {"/c/Z", "/a/a", "/b/a"},
		sizeAscending:      {"/a/a", "/b/a", "/c/Z"},
		nameAscending:      {"/a/a", "/b/a", "/c/Z"},
		nameDescending:     {"/c/Z", "/a/a", "/b/a"},
		modifiedDescending: {"/c/Z", "/a/a", "/b/a"},
		modifiedAscending:  {"/a/a", "/b/a", "/c/Z"},
	} {
		sortFiles(files, mode)
		got := []string{files[0].path, files[1].path, files[2].path}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("mode %v: %v, wanted %v", mode, got, want)
		}
	}
}

func TestIncludeExcludePrecedence(t *testing.T) {
	for _, test := range []struct {
		name    string
		include typeFilter
		exclude typeFilter
		file    string
		want    bool
	}{
		{"default includes everything", nil, nil, "LICENSE", true},
		{"explicit star includes extensionless", typeFilter{"*"}, nil, "LICENSE", true},
		{"include matches", typeFilter{"mp4", "zip"}, nil, "MOVIE.MP4", true},
		{"include rejects", typeFilter{"mp4"}, nil, "notes.txt", false},
		{"exclude beats include", typeFilter{"mp4", "zip"}, typeFilter{"mp4"}, "MOVIE.MP4", false},
		{"exclude with implicit all", nil, typeFilter{"log"}, "server.LOG", false},
		{"exclude with explicit all", typeFilter{"*"}, typeFilter{"log"}, "server.log", false},
		{"unrelated exclusion", typeFilter{"*"}, typeFilter{"log"}, "notes.txt", true},
		{"exclude all", typeFilter{"mp4"}, typeFilter{"*"}, "movie.mp4", false},
		{"compound excluded by suffix", typeFilter{"tar.gz"}, typeFilter{"gz"}, "data.tar.gz", false},
		{"compound exclusion is specific", typeFilter{"gz"}, typeFilter{"tar.gz"}, "data.gz", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			filter := fileFilter{include: test.include, exclude: test.exclude}
			if got := filter.matches(test.file); got != test.want {
				t.Errorf("matches(%q) = %v, want %v", test.file, got, test.want)
			}
		})
	}
	parsed, err := parseTypes([]string{"*", "mp4", "*"})
	if err != nil || !reflect.DeepEqual(parsed, typeFilter{"*", "mp4"}) {
		t.Fatalf("wildcard parsing = %v, %v", parsed, err)
	}
}

func TestScanAppliesExclusions(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "keep.mp4", "1")
	writeFixture(t, root, "nested/remove.zip", "12")
	writeFixture(t, root, "other.txt", "123")
	result := scanDirectory(context.Background(), root, fileFilter{include: typeFilter{"mp4", "zip"}, exclude: typeFilter{"zip"}})
	if result.err != nil || len(result.files) != 1 || result.files[0].name != "keep.mp4" || result.bytes != 1 {
		t.Fatalf("exclusion not applied: %+v", result)
	}
}
