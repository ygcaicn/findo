package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

func TestParseFindAndAppOptions(t *testing.T) {
	root := t.TempDir()
	opts, _, err := parseOptions([]string{root, "-type", "f", "-iname", "*.mp4", "-size", "+100M", "--exclude", "mov", "-mtime", "+30"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-type", "f", "-iname", "*.mp4", "-size", "+100M", "-mtime", "+30"}
	if !reflect.DeepEqual(opts.find.expression, want) || !reflect.DeepEqual(opts.filter.exclude, typeFilter{"mov"}) || len(opts.filter.include) != 0 {
		t.Fatalf("wrong find/app split: %+v", opts)
	}
	app, query, err := splitFindArgs([]string{"-EL", root, "(", "-name", "--exclude", "-o", "-newermt", "2026-01-01", ")", "!", "-empty", "-print", "--", "-x"})
	if err != nil || !reflect.DeepEqual(app, []string{"--", root}) || !reflect.DeepEqual(query.flags, []string{"-EL", "-x"}) ||
		!reflect.DeepEqual(query.expression, []string{"(", "-name", "--exclude", "-o", "-newermt", "2026-01-01", ")", "!", "-empty", "-true"}) {
		t.Fatalf("literal values or globals misparsed: app=%v query=%+v err=%v", app, query, err)
	}
}

func TestFindRejectsActionsBeforeScanning(t *testing.T) {
	root := t.TempDir()
	file := writeFixture(t, root, "protected.txt", "keep")
	for _, args := range [][]string{
		{root, "-delete"}, {root, "-exec", "rm", "{}", ";"}, {root, "-execdir", "rm", "{}", ";"},
		{root, "-ok", "rm", "{}", ";"}, {root, "-fprint", "output.txt"},
		{root, "-name"}, {root, "-maxdepth"}, {root, "-unsupported-predicate"},
	} {
		if _, _, err := parseOptions(args, io.Discard); err == nil {
			t.Errorf("must reject: %v", args)
		}
	}
	if _, err := os.Stat(file.path); err != nil {
		t.Fatal("parsing must never modify files")
	}
}

func TestFindNativePredicatesAndExclusion(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "a.TXT", "1234")
	writeFixture(t, root, "b.txt", "12")
	writeFixture(t, root, "nested/c.txt", "123456")
	writeFixture(t, root, "skip/z.txt", "1234567")
	writeFixture(t, root, "ignored.log", "12345")
	writeFixture(t, root, "empty.txt", "")
	writeFixture(t, root, "line\nbreak.txt", "12345")
	for _, test := range []struct {
		name string
		expr []string
		want []string
	}{
		{"case and size", []string{"-iname", "*.txt", "-size", "+3c"}, []string{"a.TXT", "nested/c.txt", "skip/z.txt", "line\nbreak.txt"}},
		{"or grouping", []string{"-name", "a.TXT", "-o", "-name", "b.txt"}, []string{"a.TXT", "b.txt"}},
		{"depth", []string{"-maxdepth", "1", "-name", "*.txt", "!", "-empty"}, []string{"b.txt", "line\nbreak.txt"}},
		{"minimum depth", []string{"-mindepth", "2"}, []string{"nested/c.txt", "skip/z.txt"}},
		{"prune", []string{"-name", "skip", "-prune", "-o", "-name", "c.txt"}, []string{"nested/c.txt"}},
		{"negation", []string{"!", "(", "-iname", "*.txt", "-o", "-empty", ")"}, []string{"ignored.log"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := scanWithFind(context.Background(), root, findQuery{expression: test.expr}, fileFilter{})
			if result.err != nil {
				t.Fatal(result.err)
			}
			var got []string
			for _, file := range result.files {
				relative, err := filepath.Rel(root, file.path)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, relative)
			}
			sort.Strings(got)
			sort.Strings(test.want)
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("files=%q wanted=%q", got, test.want)
			}
		})
	}
	result := scanWithFind(context.Background(), root, findQuery{expression: []string{"-type", "f"}}, fileFilter{include: typeFilter{"txt", "log"}, exclude: typeFilter{"txt"}})
	if result.err != nil || len(result.files) != 1 || result.files[0].name != "ignored.log" {
		t.Fatalf("exclude must still take precedence: %+v", result)
	}
}

func TestFindRelativePathsAndTime(t *testing.T) {
	root := t.TempDir()
	old := writeFixture(t, root, "nested/old.txt", "1234")
	writeFixture(t, root, "new.txt", "recent")
	past := time.Now().Add(-45 * 24 * time.Hour)
	if err := os.Chtimes(old.path, past, past); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	opts, _, err := parseOptions([]string{".", "-path", "./nested/*", "-mtime", "+30"}, io.Discard)
	if err != nil || opts.findRoot != "." {
		t.Fatalf("root spelling must be retained: %+v, %v", opts, err)
	}
	result := scanWithFind(context.Background(), opts.findRoot, opts.find, opts.filter)
	if result.err != nil || len(result.files) != 1 || result.files[0].name != "old.txt" || !filepath.IsAbs(result.files[0].path) {
		t.Fatalf("relative path / time predicate failed: %+v", result)
	}
}

func TestFindCancellationAndInvalidExpression(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := scanWithFind(ctx, t.TempDir(), findQuery{}, fileFilter{}); !errors.Is(result.err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", result.err)
	}
	result := scanWithFind(context.Background(), t.TempDir(), findQuery{expression: []string{"-size", "not-a-size"}}, fileFilter{})
	if result.err == nil {
		t.Fatal("native find errors must reach the UI")
	}
}
