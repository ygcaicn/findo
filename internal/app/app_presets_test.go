package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestWeWorkAppUsesAllProfileCachesAndCLIFilters(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	installOfficialRulesFixture(t)
	profiles := filepath.Join(home, "Library/Containers/com.tencent.WeWorkMac/Data/Documents/Profiles")
	video := writeFixture(t, profiles, "A9CBDA73B4A8BD8CD78727A46B769769/Caches/nested/video.mp4", "123")
	archive := writeFixture(t, profiles, "other-account/Caches/archive.zip", "12345")
	writeFixture(t, profiles, "A9CBDA73B4A8BD8CD78727A46B769769/Documents/keep.mp4", "outside caches")
	writeFixture(t, home, "unrelated.mp4", "not an app cache")

	for _, query := range [][]string{nil, {"-name", "*.mp4"}} {
		args := []string{"-q", "rule:WeWork or rule:wework"}
		if len(query) > 0 {
			args = append(args, query...)
			args = append(args, "-q", "!match:*.zip")
		}
		opts, done, err := parseOptions(args, io.Discard)
		if err != nil || done || !reflect.DeepEqual(opts.apps, []string{"wework@official"}) || len(opts.targets) != 2 {
			t.Fatalf("app options: %+v done=%v err=%v", opts, done, err)
		}
		model := newModel(opts)
		t.Cleanup(model.cancelScan)
		t.Cleanup(model.preview.Close)
		result := model.scanCommand()().(scanResult)
		want := []string{video.path, archive.path}
		if len(query) > 0 {
			want = []string{video.path}
		}
		assertScanPaths(t, result, want)
		if !strings.Contains(opts.scanLocation(), "wework") || !strings.Contains(opts.scanLocation(), "2 个扫描目录") {
			t.Fatalf("the TUI must disclose the selected app and directory count: %s", opts.scanLocation())
		}
	}
}

func TestInstalledCleanupWithoutExplicitRulesFile(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	example, err := filepath.Abs(filepath.Join("..", "..", "examples", "macos-cleanup.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	installOfficialRulesFixture(t)
	root := filepath.Join(home, "workspace")
	deltas := filepath.Join(home, "Library/Containers/com.apple.CoreDevice.CoreDeviceService/Data/Library/Caches/AppInstallationBinaryDeltas")
	reflectCache := filepath.Join(deltas, "app.reflect.personal.test")
	affineCache := filepath.Join(deltas, "app.affine.personal.test")
	writeFixture(t, reflectCache, "versions/one.delta", "reflect")
	writeFixture(t, affineCache, "two.delta", "affine")
	writeFixture(t, deltas, ".DS_Store", "metadata")
	writeFixture(t, home, "Library/Containers/com.apple.CoreDevice.CoreDeviceService/Data/Documents/keep.txt", "user data")
	packageCache := filepath.Dir(writeFixture(t, home, ".npm/_cacache/content", "package").path)
	chromeCache := filepath.Dir(writeFixture(t, home, "Library/Caches/Google/Chrome/Default/data", "cache").path)
	crashReport := writeFixture(t, home, "Library/Logs/DiagnosticReports/app.ips", "report").path
	writeFixture(t, root, "rust/Cargo.toml", "[package]\nname='example'\n")
	writeFixture(t, root, "rust/target/debug/artifact", "build")
	writeFixture(t, root, "node/package.json", `{"name":"example"}`)
	dependencies := filepath.Dir(writeFixture(t, root, "node/node_modules/dependency", "dependency").path)
	environment := filepath.Dir(writeFixture(t, root, "python/.venv/pyvenv.cfg", "home=/python").path)
	writeFixture(t, root, "source.py", "source")
	t.Chdir(root)

	want := []string{reflectCache, affineCache, packageCache, chromeCache, crashReport, filepath.Join(root, "rust/target")}
	for _, query := range []string{"rule:cleanup", "rule:cleanup label:cleanable"} {
		_, result := scanQueryOptions(t, "-q", query)
		assertScanPaths(t, result, want)
	}
	_, macosResult := scanQueryOptions(t, "-q", "rule:macos-caches@official")
	assertScanPaths(t, macosResult, []string{chromeCache, crashReport})
	_, result := scanQueryOptions(t, "-q", "rule:coredevice-deltas label:cache label:rebuildable")
	assertScanPaths(t, result, []string{reflectCache, affineCache})
	_, result = scanQueryOptions(t, "--rules-file", example, "-q", "rule:cleanup-with-dependencies")
	assertScanPaths(t, result, append(want, dependencies, environment))
}

func TestRuleOptionsRejectUnknownAndMissingSourcesStayEmpty(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	installOfficialRulesFixture(t)
	for _, expression := range []string{"rule:unknown", "rule:wework or rule:unknown", "rule:"} {
		if _, _, err := parseOptions([]string{"-q", expression}, io.Discard); err == nil {
			t.Fatalf("invalid rule accepted: %s", expression)
		}
	}
	opts, result := scanQueryOptions(t, "-q", "rule:wework")
	assertScanPaths(t, result, nil)
	if len(opts.targets) != 0 {
		t.Fatal("missing fixed sources must not fall back")
	}
	var output bytes.Buffer
	if err := Run([]string{"rule", "list"}, &output); err != nil || !strings.Contains(output.String(), "Profiles/*/Caches") {
		t.Fatalf("listing: %v %s", err, output.String())
	}
}
func TestSplitQueryOptionsPreservesLiteralFindValues(t *testing.T) {
	args, query, err := splitFindArgs([]string{"-q", "rule:wework", "-name", "--query", "--query=!backup"})
	if err != nil || !reflect.DeepEqual(args, []string{"-q", "rule:wework", "--query=!backup"}) ||
		!reflect.DeepEqual(query.expression, []string{"-name", "--query"}) {
		t.Fatalf("args=%v query=%+v err=%v", args, query, err)
	}
}

func TestAppRegistrySupportsMultipleAppsRulesAndOverlappingRoots(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := writeFixture(t, home, "cache-a/video.mp4", "1")
	b := writeFixture(t, home, "cache-b/video.mp4", "12345")
	shared := writeFixture(t, home, "cache-a/nested/shared.mp4", "1234567")
	doc := writeFixture(t, home, "extras/report.txt", "123")
	writeFixture(t, home, "cache-a/archive.zip", "excluded by app rule")
	writeFixture(t, home, "cache-a/unmatched.txt", "outside app include")
	writeFixture(t, home, "extras/ignored.log", "outside app include")
	presets, err := loadAppPresets([]byte(`[
  {"id":"one","name":"One","rules":[
    {"name":"videos","paths":["~/cache-*","~/cache-a"],"include":["mp4","zip"],"exclude":["zip"]}
  ]},
  {"id":"aaa","name":"Another","rules":[
    {"name":"overlap","paths":["~/cache-a/nested"],"include":["mp4"]},
    {"name":"documents","paths":["~/extras"],"include":["txt"]}
  ]}
]`))
	if err != nil {
		t.Fatal(err)
	}
	names, err := parseAppNames([]string{"ONE,aaa,one"}, presets)
	if err != nil || !reflect.DeepEqual(names, []string{"one", "aaa"}) {
		t.Fatalf("names=%v err=%v", names, err)
	}
	targets, err := resolveAppTargets(names, presets, home)
	if err != nil || len(targets) != 4 {
		t.Fatalf("targets=%v err=%v", targets, err)
	}
	for _, query := range []findQuery{{}, {expression: []string{"-name", "*"}}} {
		for _, test := range []struct {
			filter fileFilter
			want   []string
			bytes  int64
		}{
			{fileFilter{}, []string{a.path, b.path, shared.path, doc.path}, 16},
			{fileFilter{include: typeFilter{"mp4", "txt"}, exclude: typeFilter{"txt"}}, []string{a.path, b.path, shared.path}, 13},
			{fileFilter{include: typeFilter{"zip"}}, nil, 0},
			{fileFilter{exclude: typeFilter{"mp4"}}, []string{doc.path}, 3},
		} {
			result := scanTargets(context.Background(), targets, query, test.filter)
			assertScanPaths(t, result, test.want)
			if result.bytes != test.bytes {
				t.Fatalf("overlapping roots must not count bytes twice: got %d want %d", result.bytes, test.bytes)
			}
		}
	}
}

func TestAppRegistryRejectsInvalidRules(t *testing.T) {
	for _, data := range []string{
		`null`, `[]`, `invalid`, `[] []`,
		`[{"id":"app","name":"App","rules":[]}]`,
		`[{"id":"app","name":"App","rules":[{"name":"cache","paths":["relative"]}]}]`,
		`[{"id":"app","name":"App","rules":[{"name":"cache","paths":["~/[invalid"]}]}]`,
		`[{"id":"app","name":"App","rules":[{"name":"cache","paths":["~/cache"],"include":["../txt"]}]}]`,
		`[{"id":"app","name":"App","rules":[{"name":"cache","paths":["~/cache"],"exlcude":["db"]}]}]`,
		`[{"id":"app","name":"App","rules":[{"name":"cache","scope":"project","entry":"directory","paths":["../outside"],"directory_names":["build"]}]}]`,
		`[{"id":"app","name":"App","rules":[{"name":"cache","scope":"project","entry":"directory","paths":["."],"directory_names":["build"],"include":["js"]}]}]`,
		`[{"id":"app","name":"App","rules":[{"name":"cache","paths":["~/cache"],"directory_names":["build"]}]}]`,
		`[{"id":"app","name":"App","rules":[{"name":"cache","paths":["~/cache"]}]},
          {"id":"app","name":"Duplicate","rules":[{"name":"cache","paths":["~/cache"]}]}]`,
	} {
		if _, err := loadAppPresets([]byte(data)); err == nil {
			t.Fatalf("invalid registry accepted: %s", data)
		}
	}
	if _, err := loadAppPresets(builtinAppPresets); err != nil {
		t.Fatalf("built-in registry must be valid: %v", err)
	}
}

func TestScanTargetsPreservesOtherResultsOnErrorAndCancels(t *testing.T) {
	root := t.TempDir()
	file := writeFixture(t, root, "keep.txt", "123")
	targets := []scanTarget{{root: filepath.Join(root, "missing")}, {root: root}}
	result := scanTargets(context.Background(), targets, findQuery{}, fileFilter{})
	if result.err == nil || len(result.files) != 1 || result.files[0].path != file.path || result.bytes != 3 {
		t.Fatalf("other targets must still be scanned after a root fails: %+v", result)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := scanTargets(ctx, targets, findQuery{}, fileFilter{}); !errors.Is(result.err, context.Canceled) || len(result.files) != 0 {
		t.Fatalf("canceled scan continued: %+v", result)
	}
}

func assertScanPaths(t *testing.T, result scanResult, want []string) {
	t.Helper()
	if result.err != nil || result.skipped != 0 {
		t.Fatalf("scan failed: %+v", result)
	}
	var got []string
	for _, file := range result.files {
		got = append(got, file.path)
	}
	want = append([]string(nil), want...)
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files=%v want=%v", got, want)
	}
}
