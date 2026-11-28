package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestCollectOptionsDoNotCreateDestination(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	root := t.TempDir()
	opts, _, err := parseOptions([]string{root}, io.Discard)
	if err != nil || opts.collectPath != filepath.Join(home, "Desktop", "collect_"+opts.startedAt.Format("20060102.150405")) {
		t.Fatalf("default directory must be bound to launch time: %+v %v", opts, err)
	}
	model := newModel(opts)
	t.Cleanup(model.cancelScan)
	t.Cleanup(model.preview.Close)
	if _, err := os.Stat(filepath.Join(home, "Desktop")); !os.IsNotExist(err) || strings.Contains(model.cleanupSummary(), "收集") {
		t.Fatal("starting and quitting without collecting must not create a directory or print collection output")
	}
	destination := filepath.Join(home, "Desktop", "my collection")
	for _, flags := range [][]string{
		{"-c", "~/Desktop/my collection"},
		{"--collect=" + destination},
		{"-c" + destination},
	} {
		args := append([]string{root, "-ctime", "+1"}, flags...)
		opts, done, err := parseOptions(args, io.Discard)
		if err != nil || done || opts.collectPath != destination || opts.startedAt.IsZero() || !opts.find.active() {
			t.Fatalf("collect flags %v: opts=%+v err=%v", flags, opts, err)
		}
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatal("parsing must not create the collection directory")
	}
	file := writeFixture(t, root, "not-a-directory", "keep")
	for _, flags := range [][]string{{"-c", ""}, {"-c", file.path}, {"--collect"}} {
		if _, _, err := parseOptions(append([]string{root}, flags...), io.Discard); err == nil {
			t.Fatalf("invalid collect argument accepted: %v", flags)
		}
	}
}

func TestExitSummaryReportsCollectionDirectoryAndTotals(t *testing.T) {
	m := fixtureModel(t)
	m.collectPath = filepath.Join(t.TempDir(), "collection")
	if summary := m.cleanupSummary(); strings.Contains(summary, "收集") {
		t.Fatalf("no collection must omit collection output: %s", summary)
	}
	var moved []collectedFile
	for _, file := range m.files {
		moved = append(moved, collectedFile{source: file.path, destination: filepath.Join(m.collectPath, file.name), size: 1024})
	}
	m.applyCollectResult(collectResult{destination: m.collectPath, moved: moved})
	summary := m.cleanupSummary()
	if !strings.Contains(summary, "收集目录："+m.collectPath) || !strings.Contains(summary, "本次收集：3 个文件，合计 3.0 KiB") {
		t.Fatalf("incomplete collection summary: %s", summary)
	}
	for _, file := range moved {
		if !strings.Contains(summary, collectionMessage(file)) {
			t.Fatalf("missing per-file collection output: %s", summary)
		}
	}
}

func TestDefaultCollectDirectoryUsesStartupTimestamp(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	startedAt := time.Date(2026, 11, 28, 14, 30, 25, 0, time.FixedZone("UTC+8", 8*60*60))
	directory, _, err := prepareCollectDirectory("", startedAt)
	want := filepath.Join(home, "Desktop", "collect_20261128.143025")
	if err != nil || directory != want {
		t.Fatalf("directory=%q want=%q err=%v", directory, want, err)
	}
	again, _, err := prepareCollectDirectory("", startedAt)
	if err != nil || again != directory {
		t.Fatal("the same startup timestamp must reuse its directory")
	}
}

func TestCollectMissingFileDoesNotCreateDefaultDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	file := writeFixture(t, t.TempDir(), "gone.txt", "gone")
	if err := os.Remove(file.path); err != nil {
		t.Fatal(err)
	}
	result := collectFiles([]fileEntry{file}, "", time.Now())
	if len(result.moved) != 0 || len(result.missing) != 1 || len(result.failures) != 0 || result.destination != "" {
		t.Fatalf("missing file must only produce a missing notice: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(home, "Desktop")); !os.IsNotExist(err) {
		t.Fatal("no destination should be created when there are no movable files")
	}
}

func TestCollectPartialResultPrunesListAndPreservesTrashTotals(t *testing.T) {
	m := fixtureModel(t)
	m.toggleAllVisible()
	m = press(m, runes("p"))
	process := &previewProcess{}
	m.previewProcess = process
	moved, missing, failed := m.files[0], m.files[1], m.files[2]
	m.trashedCount, m.trashedBytes = 2, 100
	m = press(m, runes("c"))
	if !m.collecting || m.trashing {
		t.Fatal("c must start a collection operation")
	}
	result := collectResult{
		destination: t.TempDir(), moved: []collectedFile{{source: moved.path, size: 20}},
		missing: []string{missing.path}, failures: []fileFailure{{failed.path, errors.New("denied")}},
	}
	next, _ := m.Update(result)
	m = next.(model)
	if m.collecting || len(m.files) != 1 || m.files[0].path != failed.path || len(m.selected) != 1 || !m.selected[failed.path] {
		t.Fatal("moved and missing rows must disappear; failures must remain selected")
	}
	if m.collectedCount != 1 || m.collectedBytes != 20 || m.trashedCount != 2 || m.trashedBytes != 100 || len(m.undoSteps) != 0 {
		t.Fatal("collection must have independent totals and preserve deletion history")
	}
	if !m.previewOpen || m.previewPath != failed.path || !m.statusErr || !strings.Contains(m.status, "不存在") {
		t.Fatal("preview must follow the remaining file and preserve the result notice")
	}
	next, _ = m.Update(previewEvent{Type: "ready", ID: m.previewID, Path: m.previewPath, Mode: "quicklook", process: process})
	m = next.(model)
	if !m.statusErr || !strings.Contains(m.status, "失败 1") {
		t.Fatal("preview readiness must not erase collection errors")
	}
	m.applyCollectResult(result)
	if m.collectedCount != 1 || m.collectedBytes != 20 {
		t.Fatal("a repeated result must not count twice")
	}
}

func TestCollectionGuardsAndPreviewStaleEvents(t *testing.T) {
	m := fixtureModel(t)
	m.scanning = true
	m = press(m, runes("c"))
	if m.collecting {
		t.Fatal("collect must wait for scanning")
	}
	m.scanning = false
	m.collecting = true
	for _, key := range []string{"c", "d", "u", "r", "j", "l", "q", "ctrl+c"} {
		msg := runes(key)
		if key == "ctrl+c" {
			msg = tea.KeyMsg{Type: tea.KeyCtrlC}
		}
		if _, cmd := m.Update(msg); cmd != nil {
			t.Fatalf("%s must wait for collection", key)
		}
	}
	if m.cursor != 0 || len(m.selected) != 0 || m.trashing || m.restoring {
		t.Fatal("collection must block competing file actions")
	}
	m.collecting = false
	m = press(m, runes("p"))
	m.previewProcess = &previewProcess{}
	id, path := m.previewID, m.previewPath
	m, _ = sendPreviewKey(m, "j")
	next, _ := m.Update(previewEvent{Type: "key", ID: id, Path: path, Key: "c", process: m.previewProcess})
	if next.(model).collecting {
		t.Fatal("a stale preview event must not move a different file")
	}
}

func TestPreviewSpaceSelectsWithoutClosing(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	m.previewProcess = &previewProcess{}
	m, _ = sendPreviewKey(m, "space")
	if !m.previewOpen || !m.selected[m.focusedPath()] {
		t.Fatal("space in preview must select and keep the preview open")
	}
	m, _ = sendPreviewKey(m, "space")
	if !m.previewOpen || len(m.selected) != 0 {
		t.Fatal("another space must deselect without closing preview")
	}
}

func TestScanOmitsCollectedFilesInBothScanModes(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	input := writeFixture(t, root, "input/remaining.txt", "keep")
	writeFixture(t, root, "collected/already.txt", "collected")
	for _, query := range []findQuery{{}, {expression: []string{"-name", "*.txt"}}} {
		m := newModel(options{root: root, findRoot: root, find: query, collectPath: filepath.Join(root, "collected")})
		t.Cleanup(m.cancelScan)
		t.Cleanup(m.preview.Close)
		assertScanPaths(t, m.scanCommand()().(scanResult), []string{input.path})
	}
	m := newModel(options{root: filepath.Join(root, "input"), collectPath: root})
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	assertScanPaths(t, m.scanCommand()().(scanResult), []string{input.path})
}
