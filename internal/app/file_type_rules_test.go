package app

import (
	"io"
	"path/filepath"
	"testing"
)

func TestFileTypeRulesClassifyFilesAcrossRootsAndCompose(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	photo := writeFixture(t, home, "Downloads/assets/camera.HEIC", "123")
	text := writeFixture(t, home, "Downloads/assets/readme.MD", "1234")
	pdf := writeFixture(t, home, "Downloads/assets/book.PDF", "12345")
	audio := writeFixture(t, home, "Program/music/song.FLAC", "123456")
	video := writeFixture(t, home, "Program/movies/clip.MOV", "1234567")
	writeFixture(t, home, "Program/code/source.ts", "source")
	writeFixture(t, home, "Program/archive.zip", "archive")
	writeFixture(t, home, "Downloads/not-a-file.JPG/skip.bin", "not an image")
	writeFixture(t, home, "Elsewhere/private.png", "outside roots")
	for _, test := range []struct {
		rules string
		flags []string
		want  []string
	}{
		{"PhOtO", nil, []string{photo.path}},
		{"doc", nil, []string{text.path, pdf.path}},
		{"audio", nil, []string{audio.path}},
		{"video", nil, []string{video.path}},
		{"media", nil, []string{photo.path, audio.path, video.path}},
		{"photo,doc", nil, []string{photo.path, text.path, pdf.path}},
		{"media,photo,audio,video", nil, []string{photo.path, audio.path, video.path}},
		{"media", []string{"-q", "!.heic !.mov"}, []string{audio.path}},
		{"media", []string{"-q", "match:*.mov"}, []string{video.path}},
		{"media", []string{"-iname", "*.mov"}, []string{video.path}},
	} {
		t.Run(test.rules+filepath.Join(test.flags...), func(t *testing.T) {
			args := append([]string{"-q", testRuleQuery(test.rules), "~/Downloads", "~/Program"}, test.flags...)
			opts, _, err := parseOptions(args, io.Discard)
			if err != nil || opts.directories || len(opts.ruleRoots) != 2 {
				t.Fatalf("file category options: %+v %v", opts, err)
			}
			m := newModel(opts)
			t.Cleanup(m.cancelScan)
			t.Cleanup(m.preview.Close)
			result := m.scanCommand()().(scanResult)
			assertScanPaths(t, result, test.want)
			for _, entry := range result.files {
				if entry.isDirectory() {
					t.Fatal("file categories must not include similarly named directories")
				}
			}
		})
	}
}

func TestFileTypeRuleDefaultRootAndRelativeFindSpelling(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	photo := writeFixture(t, home, "Downloads/assets/camera.JPG", "123")
	writeFixture(t, home, "Program/other.png", "outside default root")
	t.Chdir(filepath.Join(home, "Downloads"))
	opts, _, err := parseOptions([]string{"-q", "rule:photo"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	assertScanPaths(t, m.scanCommand()().(scanResult), []string{photo.path})
	t.Chdir(home)
	opts, _, err = parseOptions([]string{home, ".", "-q", "rule:photo", "-path", "./Downloads/assets/*"}, io.Discard)
	if err != nil || len(opts.ruleRoots) != 2 {
		t.Fatalf("find spellings must remain independent: %+v %v", opts, err)
	}
	m = newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	assertScanPaths(t, m.scanCommand()().(scanResult), []string{photo.path})
	_, result := scanQueryOptions(t, home, "-q", "rule:photo", "-type", "d")
	assertScanPaths(t, result, nil)
}

func TestFileTypesAndDirectoryRulesComposeWithoutDuplicatingContents(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	photo := writeFixture(t, root, "assets/photo.jpg", "123")
	writeFixture(t, root, "app/.venv/pyvenv.cfg", "cfg")
	writeFixture(t, root, "app/.venv/package/icon.png", "1234")
	opts, _, err := parseOptions([]string{root, "-q", "rule:photo or rule:venv"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	result := m.scanCommand()().(scanResult)
	assertScanPaths(t, result, []string{photo.path, filepath.Join(root, "app/.venv")})
	if result.bytes != 10 {
		t.Fatalf("images inside a whole directory must not count twice: %d", result.bytes)
	}
}

func TestMediaRuleIsTheUnionOfPhotoAudioAndVideo(t *testing.T) {
	presets, err := loadAppPresets(builtinAppPresets)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := newRuleCatalog(presets)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.queries["media"].node == nil {
		t.Fatal("media must compose nested rules")
	}
	for _, preset := range presets {
		for _, rule := range preset.Rules {
			for _, extension := range rule.Include {
				entry := searchEntry{file: fileEntry{name: "sample." + extension}}
				want := catalog.matches("photo", entry) || catalog.matches("audio", entry) || catalog.matches("video", entry)
				if catalog.matches("media", entry) != want {
					t.Fatalf("media union differs for %s", extension)
				}
			}
		}
	}
}
