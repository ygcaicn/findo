package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFastFileQueriesMatchNativeBackend(t *testing.T) {
	home, root, _ := queryFixture(t)
	now := time.Now()
	for index, extension := range []string{"JPG", "pdf", "tar.gz", "txt", "png", "bin"} {
		file := writeFixture(t, root, fmt.Sprintf("data/name-%d.%s", index, extension), "123456")
		if err := os.Chtimes(file.path, now.Add(-10*time.Hour), now.Add(-10*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "data/name-0.JPG"), filepath.Join(root, "link.JPG")); err != nil {
		t.Fatal(err)
	}
	for _, expression := range []string{
		"rule:photo", ".pdf or .jpg", "!(.jpg or .png)", "match:*/data/* size:+3c",
		"re:.*\\.(jpg|pdf)$", "!(size:+3c .jpg)", "size:-4c or rule:doc",
		"mtime:-1d !backup", "!type:d", "(rule:doc or rule:photo) !match:*/data/*",
		"iname:*.JPG", "name:*.pdf", "ipath:*/data/*.PNG", "path:*/data/*.JPG",
		"iname:*.pdf or ipath:*.jpg", "!iname:*.png maxdepth:2",
		"match:*.JPG", "imath:*.JPG",
	} {
		t.Run(expression, func(t *testing.T) {
			fast, fastResult := scanQueryOptions(t, root, "-q", expression)
			native, nativeResult := scanQueryOptions(t, root, "-name", "*", "-q", expression)
			if !fast.plan.native.active() && len(fast.targets) == 0 {
				t.Fatal("fixture had no sources")
			}
			var want []string
			for _, file := range nativeResult.files {
				want = append(want, file.path)
			}
			assertScanPaths(t, fastResult, want)
			if fastResult.bytes != nativeResult.bytes {
				t.Fatal("logical sizes differ across backends")
			}
			tasks, err := native.plan.resolve()
			if err != nil {
				t.Fatal(err)
			}
			for _, task := range tasks {
				if task.fastWalk {
					t.Fatal("native predicates must keep the native backend")
				}
			}
		})
	}
	_ = home
}
func TestStaticRuleCacheNeverFreezesMetadataRules(t *testing.T) {
	presets, err := loadAppPresets(builtinAppPresets)
	if err != nil {
		t.Fatal(err)
	}
	presets = append(presets, appPreset{ID: "sized", Name: "Sized", Query: "size:+3c"})
	catalog, err := newRuleCatalog(presets)
	if err != nil {
		t.Fatal(err)
	}
	annotations, err := newRuleAnnotations(catalog, []scanTarget{{root: "/fixture"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := fileEntry{path: "/fixture/a.jpg", name: "a.jpg", size: 5}
	annotations.apply(&file, time.Now())
	query, err := parseListSearchWithRules("rule:sized", catalog)
	if err != nil || !query.matches(file) {
		t.Fatal(err)
	}
	file.size = 1
	if query.matches(file) {
		t.Fatal("cached rule truth must not freeze a size predicate")
	}
	file.name = "a.txt"
	file.path = "/fixture/a.txt"
	annotations.apply(&file, time.Now())
	photo, _ := parseListSearchWithRules("rule:photo", catalog)
	if photo.matches(file) {
		t.Fatal("reannotation must clear old static rule bits")
	}
}
func TestFastScanCancellationAndAliasLabels(t *testing.T) {
	root := t.TempDir()
	for index := 0; index < 600; index++ {
		writeFixture(t, root, fmt.Sprintf("batch/%d.jpg", index), "data")
	}
	opts, _, err := parseOptions([]string{root, "-q", "rule:photo"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := opts.plan.scan(ctx); result.err == nil {
		t.Fatal("canceled scan must report cancellation")
	}
	labels := uniquePathLabels(map[string]bool{"/a//b": true, "/a/b": true})
	if labels["/a//b"] == labels["/a/b"] {
		t.Fatal("unclean alias labels must terminate and remain distinct")
	}
}
func TestConfigRelativeRootTreatsBaseAsLiteral(t *testing.T) {
	home, _, _ := queryFixture(t)
	file := writeFixture(t, home, "config[local]/cache/photo.jpg", "image")
	config := configFixture(t, home, "config[local]/rules.yaml", "version: 1\nrules:\n  local:\n    sources:\n      - roots: {mode: replace, paths: [cache]}\n        select: {files: true}\n")
	_, result := scanQueryOptions(t, "--rules-file", config, "-q", "rule:local")
	assertScanPaths(t, result, []string{file.path})
}

func TestLargeRuleCatalogUsesGeneralMemoFallback(t *testing.T) {
	var presets []appPreset
	for index := 0; index < 90; index++ {
		presets = append(presets, appPreset{ID: fmt.Sprintf("r%d", index), Name: "Rule", Query: fmt.Sprintf("match:*.ext%d", index)})
	}
	catalog, err := newRuleCatalog(presets)
	if err != nil {
		t.Fatal(err)
	}
	query, err := parseListSearchWithRules("rule:r89 !rule:r88", catalog)
	if err != nil {
		t.Fatal(err)
	}
	file := fileEntry{path: "/fixture/name.ext89", name: "name.ext89"}
	if !query.matches(file) {
		t.Fatal("large catalogs must match rules beyond the bitmap")
	}
}
