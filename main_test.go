package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseOptionsInterspersedAndRepeatedTypes(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	opts, done, err := parseOptions([]string{root, "-t", "MP4,.zip", "-t", "tar.gz"}, io.Discard)
	if err != nil || done || opts.root != root || !reflect.DeepEqual(opts.filter.include, typeFilter{"mp4", "zip", "tar.gz"}) {
		t.Fatalf("opts = %+v, done = %v, err = %v", opts, done, err)
	}
}

func TestParseOptionsRejectsBadInput(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := writeFixture(t, root, "file.txt", "test")
	for _, args := range [][]string{
		{root, root}, {file.path}, {filepath.Join(root, "missing")},
		{root, "--unknown"}, {root, "-t", "../zip"}, {root, "-t", ""},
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

func TestIncludeAliasesAccumulateAndExcludeWinsRegardlessOfOrder(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{
		{root, "--include", "mp4", "--type", "zip", "-t", "log", "--exclude", "mp4", "-x", "log"},
		{root, "--exclude", "mp4,log", "--include", "mp4,zip,log"},
	} {
		opts, _, err := parseOptions(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(opts.filter.include, typeFilter{"mp4", "zip", "log"}) || !reflect.DeepEqual(opts.filter.exclude, typeFilter{"mp4", "log"}) {
			t.Fatalf("unexpected filter: %+v", opts.filter)
		}
		if opts.filter.matches("movie.mp4") || !opts.filter.matches("archive.zip") || opts.filter.matches("server.log") {
			t.Fatal("exclude must win regardless of argument order")
		}
	}
	opts, _, err := parseOptions([]string{root, "--include", "*", "--exclude", "log"}, io.Discard)
	if err != nil || !opts.filter.matches("LICENSE") || opts.filter.matches("server.log") {
		t.Fatalf("wildcard filter: %+v, %v", opts.filter, err)
	}
	if _, _, err := parseOptions([]string{root, "--exclude", ""}, io.Discard); err == nil {
		t.Fatal("empty exclude should fail")
	}
}
