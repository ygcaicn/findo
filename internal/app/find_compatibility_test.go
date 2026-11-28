//go:build (darwin || linux) && cgo

package app

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindCompatiblePatternPrefixesMatchSystemFind(t *testing.T) {
	directory, err := os.MkdirTemp(".", ".findo-find-compat-")
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	spelling := "./" + filepath.Base(directory) + "/"
	first := indexTestOptions(t, spelling, "--index", "-q", "path:./*")
	second := indexTestOptions(t, root, "--index", "-q", "path:./*")
	if first.indexKey == second.indexKey {
		t.Fatal("find path spelling must be part of the query cache fingerprint")
	}
	for _, name := range []string{"alpha.so", "UPPER.SO", "É.SO", "aaaa.so", "a+b.so", "(literal).so", ".hidden.so", "line\nbreak.so", "nested/child.so"} {
		writeFixture(t, root, name, "library")
	}
	for _, test := range []struct{ prefix, pattern string }{
		{"name", "*.so"}, {"iname", "*.SO"}, {"name", "[[:upper:]]*.SO"},
		{"iname", "é.so"},
		{"name", ".*"}, {"name", "[unclosed"},
		{"path", spelling + "nested/*"}, {"ipath", spelling + "*/CHILD.SO"},
		{"path", spelling + "[[:alpha:]]*.so"},
		{"match", spelling + "*.so"}, {"imath", spelling + "*.SO"},
		{"regex", `.*\.so`}, {"regex", `.*\.SO`}, {"regex", `alpha\.so`},
		{"regex", `.*/\(a\)\1.*\.so`}, {"regex", `.*/a+b\.so`},
		{"regex", spelling + `nested/.*\.so`},
	} {
		t.Run(test.prefix+"/"+test.pattern, func(t *testing.T) {
			native := test.prefix
			if native == "match" {
				native = "path"
			}
			if native == "imath" {
				native = "ipath"
			}
			output, err := exec.Command("/usr/bin/find", spelling, "-type", "f", "-"+native, test.pattern, "-print0").Output()
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, path := range strings.Split(string(output), "\x00") {
				if path != "" {
					path, err = canonicalQueryPath(path, map[string]string{})
					if err != nil {
						t.Fatal(err)
					}
					want = append(want, path)
				}
			}
			// Quote the pattern inside the query, retaining regex/glob escapes.
			query := "type:f " + test.prefix + ":\"" + test.pattern + "\""
			_, result := scanQueryOptions(t, spelling, "-q", query)
			assertScanPaths(t, result, want)
			path := filepath.Join(t.TempDir(), "patterns.fo")
			indexed, _ := openTestIndex(t, spelling, "--index-root", path, "-q", query)
			assertScanPaths(t, indexed.plan.scan(t.Context()), want)
		})
	}
}

func TestOnlyFileAndDirectoryTypesAreAccepted(t *testing.T) {
	root := t.TempDir()
	for _, kind := range []string{"l", "b", "c", "p", "s", "file", "dir", "directory", "F", "D"} {
		for _, args := range [][]string{{root, "-type", kind}, {root, "-q", "type:" + kind}} {
			if _, _, err := parseOptions(args, io.Discard); err == nil {
				t.Errorf("unsupported type accepted: %v", args)
			}
		}
	}
	if _, err := parseListSearch("regex:["); err == nil {
		t.Fatal("invalid find regex must fail at compilation")
	}
}
