package app

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"testing"
)

func TestCloudStorageDefaultExclusionAndIncludeOption(t *testing.T) {
	root := incrementalRoot(t)
	local := writeFixture(t, root, "Downloads/local.txt", "local")
	cloud := writeFixture(t, root, "Library/CloudStorage/provider/cloud.txt", "cloud")
	cloudPDF := writeFixture(t, root, "Library/CloudStorage/provider/cloud.pdf", "pdf")
	all := []string{local.path, cloud.path, cloudPDF.path}
	for _, test := range []struct {
		name string
		args []string
		want []string
	}{
		{"default", []string{root}, []string{local.path}},
		{"blank_query", []string{root, "-q", "   "}, []string{local.path}},
		{"or_query", []string{root, "-q", ".txt or .pdf"}, []string{local.path}},
		{"repeated_queries", []string{root, "-q", ".txt or .pdf", "-q", "match:*.pdf"}, nil},
		{"native_find", []string{root, "-name", "*.txt"}, []string{local.path}},
		{"include", []string{root, "--include-cloud"}, all},
		{"include_before_root", []string{"--include-cloud=true", root, "-q", ".txt or .pdf"}, all},
		{"include_native_find", []string{root, "-name", "*.txt", "--include-cloud"}, []string{local.path, cloud.path}},
		{"disabled", []string{root, "--include-cloud=false"}, []string{local.path}},
		{"last_value_wins", []string{root, "--include-cloud", "--include-cloud=false"}, []string{local.path}},
		{"explicit_exclusion", []string{root, "--include-cloud", "-q", "!Library/CloudStorage"}, []string{local.path}},
		{"cloud_root", []string{filepath.Dir(cloud.path)}, nil},
		{"included_cloud_root", []string{filepath.Dir(cloud.path), "--include-cloud"}, []string{cloud.path, cloudPDF.path}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, result := scanQueryOptions(t, test.args...)
			assertScanPaths(t, result, test.want)
		})
	}
	if _, _, err := parseOptions([]string{root, "--include-cloud=invalid"}, io.Discard); err == nil {
		t.Fatal("invalid include-cloud boolean accepted")
	}
	opts, _, err := parseOptions([]string{root, "-name", "--include-cloud"}, io.Discard)
	if err != nil || opts.query != "!Library/CloudStorage" {
		t.Fatalf("native predicate value changed the cloud default: query=%q err=%v", opts.query, err)
	}
}

func TestCloudStorageExclusionConstrainsFixedRuleBranches(t *testing.T) {
	root := incrementalRoot(t)
	local := writeFixture(t, root, "Downloads/local.txt", "local")
	cloud := writeFixture(t, root, "Library/CloudStorage/provider/cloud.pdf", "cloud")
	config := configFixture(t, t.TempDir(), "rules.yaml", fmt.Sprintf(`version: 1
rules:
  cloud:
    sources:
      - roots:
          mode: replace
          paths: [%q]
        select:
          files: true
`, filepath.Dir(cloud.path)))
	args := []string{filepath.Dir(local.path), "--rules-file", config, "-q", "rule:cloud or .txt"}
	_, excluded := scanQueryOptions(t, args...)
	assertScanPaths(t, excluded, []string{local.path})
	_, included := scanQueryOptions(t, append(args, "--include-cloud")...)
	assertScanPaths(t, included, []string{local.path, cloud.path})
}

func TestCloudStorageOptionWithQueryAndRootIndexes(t *testing.T) {
	root := incrementalRoot(t)
	local := writeFixture(t, root, "Downloads/local.txt", "local")
	cloud := writeFixture(t, root, "Library/CloudStorage/provider/cloud.txt", "cloud")
	for _, mode := range []string{"--index", "--index-root"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cloud.fo")
			var firstKey string
			for index, include := range []bool{true, false, true} {
				args := []string{root, mode, path, "-q", ".txt"}
				want := []string{local.path}
				if include {
					args = append(args, "--include-cloud")
					want = append(want, cloud.path)
				}
				opts, session := openTestIndex(t, args...)
				assertScanPaths(t, opts.plan.scan(context.Background()), want)
				if index == 0 {
					firstKey = opts.indexKey
				} else if mode == "--index" && (opts.indexKey == firstKey) != include {
					t.Fatal("cloud exclusion was not reflected in the query cache key")
				}
				if err := session.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
