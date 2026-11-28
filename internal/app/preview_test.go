package app

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestPreviewHelperProcess(t *testing.T) {
	if os.Getenv("FINDO_PREVIEW_HELPER") != "1" {
		return
	}
	decoder := json.NewDecoder(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	var frame *previewFrame
	for {
		var request previewRequest
		if decoder.Decode(&request) != nil {
			os.Exit(0)
		}
		if request.Path == "exit" {
			os.Exit(0)
		}
		if frame == nil {
			frame = request.Frame
		}
		if request.Path == "move-and-resize" {
			frame = &previewFrame{X: -1200, Y: 180, Width: 820, Height: 620}
			_ = encoder.Encode(previewEvent{Type: "frame", Frame: frame})
		}
		if request.Path == "crash" {
			// A stream of geometry updates must not wait for the TUI to read.
			for range 100 {
				_ = encoder.Encode(previewEvent{Type: "frame", Frame: frame})
			}
			os.Exit(1)
		}
		if request.Path == "close" {
			_ = encoder.Encode(previewEvent{ID: request.ID, Type: "closed", Path: request.Path, Frame: frame})
			os.Exit(0)
		}
		_ = encoder.Encode(previewEvent{ID: request.ID, Type: "ready", Path: request.Path, Mode: request.Mode, PID: os.Getpid(), Frame: frame})
	}
}

func helperPreviewController(t *testing.T) *previewController {
	t.Helper()
	p := newPreviewController()
	p.command = func() (*exec.Cmd, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestPreviewHelperProcess$")
		cmd.Env = append(os.Environ(), "FINDO_PREVIEW_HELPER=1")
		return cmd, nil
	}
	t.Cleanup(p.Close)
	return p
}

func waitPreviewReady(t *testing.T, process *previewProcess, id uint64) previewEvent {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case event := <-process.events:
			if event.Type == "error" {
				t.Fatalf("native host: %s", event.Message)
			}
			if event.Type == "ready" && event.ID == id {
				return event
			}
		case exit := <-process.done:
			t.Fatalf("preview exited before ready: %+v", exit)
		case <-timeout:
			t.Fatal("preview never became ready")
		}
	}
}

func waitPreview(t *testing.T, process *previewProcess) previewExited {
	t.Helper()
	select {
	case event := <-process.done:
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("preview process did not exit")
		return previewExited{}
	}
}

func TestPreviewNewestRequestWinsAndCloseRejectsPendingStart(t *testing.T) {
	p := helperPreviewController(t)
	oldID, latestID := p.request(), p.request()
	if got := p.apply(oldID, "old"); got.process != nil || got.err != nil {
		t.Fatalf("outdated request started: %+v", got)
	}
	started := p.apply(latestID, "first")
	if started.err != nil || started.process == nil {
		t.Fatalf("preview did not start: %+v", started)
	}
	first := waitPreviewReady(t, started.process, latestID)
	newID := p.request()
	next := p.apply(newID, "second")
	if next.err != nil || next.process != started.process {
		t.Fatalf("path update must reuse the native host: %+v", next)
	}
	second := waitPreviewReady(t, next.process, newID)
	if second.PID != first.PID || second.Path != "second" {
		t.Fatal("the same host must show the updated path")
	}
	pendingID := p.request()
	p.Close()
	if event := waitPreview(t, next.process); event.err != nil {
		t.Fatalf("EOF should close the host gracefully: %v", event.err)
	}
	if got := p.apply(pendingID, "late"); got.process != nil || got.err != nil {
		t.Fatalf("start after shutdown: %+v", got)
	}
}

func TestPreviewNormalExitAndStartFailure(t *testing.T) {
	p := helperPreviewController(t)
	started := p.apply(p.request(), "exit")
	if started.process == nil || started.err != nil {
		t.Fatalf("preview did not start: %+v", started)
	}
	if event := waitPreview(t, started.process); event.err != nil {
		t.Fatal(event.err)
	}
	p.command = func() (*exec.Cmd, error) { return exec.Command("/findo-test-missing-command"), nil }
	if result := p.apply(p.request(), "missing"); result.err == nil || result.process != nil {
		t.Fatalf("expected start failure: %+v", result)
	}
}

func TestPreviewFrameSurvivesCrashFallbackAndReopen(t *testing.T) {
	p := helperPreviewController(t)
	first := p.apply(p.request(), "move-and-resize")
	if first.err != nil || first.process == nil {
		t.Fatalf("start: %+v", first)
	}
	frame := waitPreviewReady(t, first.process, first.id).Frame
	if !frame.valid() {
		t.Fatal("expected the moved and resized frame")
	}
	p.apply(p.request(), "crash")
	if exit := waitPreview(t, first.process); exit.err == nil {
		t.Fatal("expected a crashed host")
	}
	fallback := p.apply(p.request(), "movie.mov", "player")
	if fallback.err != nil || fallback.process == nil || fallback.process == first.process {
		t.Fatalf("restart: %+v", fallback)
	}
	ready := waitPreviewReady(t, fallback.process, fallback.id)
	if ready.Frame == nil || *ready.Frame != *frame || ready.Mode != "player" {
		t.Fatalf("fallback must restore the frame: %+v", ready)
	}
	next := p.apply(p.request(), "next.txt")
	ready = waitPreviewReady(t, next.process, next.id)
	if ready.Frame == nil || *ready.Frame != *frame || ready.Mode != "quicklook" {
		t.Fatalf("next file must keep the frame: %+v", ready)
	}
	p.apply(p.request(), "")
	if exit := waitPreview(t, next.process); exit.err != nil {
		t.Fatal(exit.err)
	}
	reopened := p.apply(p.request(), "reopened.txt")
	if reopened.err != nil || reopened.process == nil {
		t.Fatalf("reopen: %+v", reopened)
	}
	ready = waitPreviewReady(t, reopened.process, reopened.id)
	if ready.Frame == nil || *ready.Frame != *frame {
		t.Fatalf("reopened preview must restore the frame: %+v", ready)
	}
}

func TestPreviewFrameValidation(t *testing.T) {
	for _, frame := range []*previewFrame{
		nil, {}, {Width: -1, Height: 500}, {Width: 500},
		{X: math.Inf(1), Width: 500, Height: 500},
		{Y: math.NaN(), Width: 500, Height: 500},
	} {
		if frame.valid() {
			t.Fatalf("invalid frame accepted: %+v", frame)
		}
	}
	if !(&previewFrame{X: -1200, Y: -200, Width: 820, Height: 620}).valid() {
		t.Fatal("other displays may have negative screen coordinates")
	}
}

func TestPreviewPToggleSelectionAndCursorFollow(t *testing.T) {
	m := fixtureModel(t)
	next, cmd := m.Update(runes("p"))
	m = next.(model)
	if cmd == nil || !m.previewOpen || m.previewPath != m.files[0].path || len(m.selected) != 0 {
		t.Fatal("p should preview without selecting")
	}
	firstID := m.previewID
	m = press(m, runes(" "))
	if len(m.selected) != 1 || !m.previewOpen {
		t.Fatal("Space should select while preserving preview")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyDown})
	if !m.previewOpen || m.previewPath != m.files[1].path || m.previewID <= firstID {
		t.Fatal("preview should follow the cursor")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.previewOpen || len(m.selected) != 1 {
		t.Fatal("Esc should close preview without clearing selection")
	}
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.previewOpen {
		t.Fatal("Enter remains a preview alias")
	}
	m = press(m, runes("p"))
	if m.previewOpen {
		t.Fatal("p should close the preview")
	}
	m = press(m, runes("p"))
	m = press(m, runes("q"))
	if m.previewOpen || m.preview.closed {
		t.Fatal("q with a preview open must close only the preview")
	}
}

func TestPreviewStaleExitAndEmptyResults(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	oldID := m.previewID
	m = press(m, tea.KeyMsg{Type: tea.KeyDown})
	next, _ := m.Update(previewExited{id: oldID})
	m = next.(model)
	if !m.previewOpen {
		t.Fatal("previous preview exit must not close its replacement")
	}
	m = press(m, runes("/missing-name"))
	if m.previewOpen || len(m.visible) != 0 {
		t.Fatal("no matching file should close preview")
	}
}

func TestNativePreviewEventsKeepListInSync(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	process := &previewProcess{}
	m.previewProcess = process
	next, _ := m.Update(previewEvent{Type: "navigate", Delta: 1, process: process})
	m = next.(model)
	if m.cursor != 1 || m.previewPath != m.files[1].path {
		t.Fatal("native arrow event must move the TUI cursor and update its preview")
	}
	next, _ = m.Update(previewEvent{Type: "select", Path: m.files[1].path, process: process})
	m = next.(model)
	if !m.selected[m.files[1].path] {
		t.Fatal("native selection event must update the TUI")
	}
	next, _ = m.Update(previewEvent{Type: "closed", ID: m.previewID - 1, process: process})
	m = next.(model)
	if !m.previewOpen {
		t.Fatal("stale close event must not close the new item")
	}
	next, _ = m.Update(previewEvent{Type: "closed", ID: m.previewID, process: process})
	if next.(model).previewOpen {
		t.Fatal("current panel close event must close the preview")
	}
}

func sendPreviewKey(m model, key string) (model, tea.Cmd) {
	next, cmd := m.Update(previewEvent{Type: "key", ID: m.previewID, Path: m.previewPath, Key: key, process: m.previewProcess})
	return next.(model), cmd
}

func TestPreviewFileActionsFollowTUIRules(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	process := &previewProcess{}
	m.previewProcess = process
	m, _ = sendPreviewKey(m, "j")
	if m.cursor != 1 || m.previewPath != m.files[1].path {
		t.Fatal("j must move down and update the native preview")
	}
	m, _ = sendPreviewKey(m, "k")
	if m.cursor != 0 {
		t.Fatal("k must move up")
	}
	m, _ = sendPreviewKey(m, "space")
	first := m.focusedPath()
	m, _ = sendPreviewKey(m, "j")
	second := m.focusedPath()
	m, _ = sendPreviewKey(m, "tab")
	if !m.selected[first] || !m.selected[second] || len(m.selected) != 2 {
		t.Fatal("preview selection must use the TUI's selected files")
	}
	m, _ = sendPreviewKey(m, "s")
	if m.sort != sizeAscending || m.focusedPath() != second {
		t.Fatal("sorting in preview must preserve the focused file")
	}
	var cmd tea.Cmd
	m, cmd = sendPreviewKey(m, "d")
	if !m.trashing || cmd == nil || len(m.trashTargets()) != 2 {
		t.Fatal("d must trash all selected files")
	}
	next, _ := m.Update(trashResult{removed: []string{first, second}})
	m = next.(model)
	if len(m.files) != 1 || len(m.selected) != 0 || !m.previewOpen || m.previewPath != m.files[0].path || m.previewProcess != process {
		t.Fatal("deleting selected files must continue previewing the remaining file")
	}
	last := m.focusedPath()
	m, _ = sendPreviewKey(m, "backspace")
	if !m.trashing {
		t.Fatal("Backspace must also trash from the preview")
	}
	next, _ = m.Update(trashResult{removed: []string{last}})
	m = next.(model)
	if len(m.files) != 0 || m.previewOpen {
		t.Fatal("deleting the last file must close preview")
	}
}

func TestPreviewStaleDeleteAndBusyKeysAreIgnored(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	process := &previewProcess{}
	m.previewProcess = process
	oldID, oldPath := m.previewID, m.previewPath
	m, _ = sendPreviewKey(m, "j")
	next, _ := m.Update(previewEvent{Type: "key", ID: oldID, Path: oldPath, Key: "d", process: process})
	m = next.(model)
	if m.trashing || len(m.files) != 3 {
		t.Fatal("an event from the previous preview must not delete the new file")
	}
	m.scanning = true
	m, _ = sendPreviewKey(m, "d")
	if m.trashing {
		t.Fatal("preview delete must respect the scanner guard")
	}
	m.scanning, m.trashing = false, true
	path := m.focusedPath()
	for _, key := range []string{"j", "k", "l", "a", "d", "s", "shift+down"} {
		m, _ = sendPreviewKey(m, key)
	}
	if m.focusedPath() != path || len(m.selected) != 0 || m.sort != sizeDescending {
		t.Fatal("file operations must be ignored while Trash is running")
	}
}

func TestVideoPreviewCrashFallsBackOnlyOnce(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	process := &previewProcess{}
	m.previewProcess = process
	next, cmd := m.Update(previewExited{id: m.previewID, process: process, err: errors.New("crashed")})
	m = next.(model)
	if cmd == nil || !m.previewOpen || m.previewMode != "player" {
		t.Fatal("video crash should request the native player")
	}
	m.previewProcess = process
	next, _ = m.Update(previewExited{id: m.previewID, process: process, err: errors.New("player failed")})
	if next.(model).previewOpen {
		t.Fatal("player failure must not create a restart loop")
	}
}

func TestStalePreviewOpenDoesNotScheduleAnOpen(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("p"))
	process := &previewProcess{events: make(chan previewEvent, 1), done: make(chan previewExited)}
	m.previewProcess = process
	id, path := m.previewID, m.previewPath
	m, _ = sendPreviewKey(m, "j")
	process.events <- previewEvent{Type: "ready", ID: m.previewID, Path: m.previewPath, process: process}
	next, cmd := m.Update(previewEvent{Type: "key", ID: id, Path: path, Key: "x", process: process})
	if !strings.Contains(next.(model).status, "待当前文件显示") {
		t.Fatal("opening must wait until the current preview is displayed")
	}
	if _, ok := cmd().(previewEvent); !ok {
		t.Fatal("a stale x event must only wait for the next preview event, not schedule open")
	}
}

func TestNativeHostReopensAfterWindowCloses(t *testing.T) {
	p := helperPreviewController(t)
	a := p.apply(p.request(), "close")
	if a.err != nil || a.process == nil {
		t.Fatalf("start: %+v", a)
	}
	if exit := waitPreview(t, a.process); exit.err != nil {
		t.Fatal(exit.err)
	}
	b := p.apply(p.request(), "second")
	if b.err != nil || b.process == nil || b.process == a.process {
		t.Fatalf("reopen: %+v", b)
	}
	waitPreviewReady(t, b.process, b.id)
	p.Close()
	waitPreview(t, b.process)
}

func TestNativePreviewIntegration(t *testing.T) {
	if runtime.GOOS != "darwin" || !nativePreviewSupported || os.Getenv("FINDO_TEST_PREVIEW") != "1" {
		t.Skip("set FINDO_TEST_PREVIEW=1 on macOS to open temporary Quick Look windows")
	}
	p := newPreviewController()
	defer p.Close()
	expectedFrame := previewFrame{X: 120, Y: 140, Width: 820, Height: 620}
	p.frame = &expectedFrame
	root := t.TempDir()
	first := writeFixture(t, root, "findo-preview 中文 ' test.txt", "First Quick Look file\n")
	second := writeFixture(t, root, "findo-preview second.txt", "Second Quick Look file\n")
	a := p.apply(p.request(), first.path)
	if a.err != nil || a.process == nil {
		t.Fatalf("native start failed: %+v", a)
	}
	eventA := waitPreviewReady(t, a.process, a.id)
	if eventA.Mode != "quicklook" {
		t.Fatalf("expected QLPreviewPanel, got %q", eventA.Mode)
	}
	if eventA.Frame == nil || *eventA.Frame != expectedFrame {
		t.Fatalf("initial window must restore the requested frame: %+v", eventA.Frame)
	}
	// Quick Look can finish its content layout after the ready event.
	time.Sleep(300 * time.Millisecond)
	p.mu.Lock()
	settledFrame := p.frame
	p.mu.Unlock()
	if settledFrame == nil || *settledFrame != expectedFrame {
		t.Fatalf("asynchronous content layout changed the preferred frame: %+v", settledFrame)
	}
	b := p.apply(p.request(), second.path)
	if b.err != nil || b.process == nil || b.process != a.process {
		t.Fatalf("native host must be reused: %+v", b)
	}
	eventB := waitPreviewReady(t, b.process, b.id)
	if eventA.PID != eventB.PID || eventB.Path != second.path {
		t.Fatal("path updates must reuse the same native host")
	}
	if eventB.Frame == nil || *eventB.Frame != *eventA.Frame {
		t.Fatalf("file switch changed the window frame: %+v -> %+v", eventA.Frame, eventB.Frame)
	}
	if movie := os.Getenv("FINDO_TEST_PREVIEW_FILE"); movie != "" {
		c := p.apply(p.request(), movie)
		eventC := waitPreviewReady(t, c.process, c.id)
		if eventC.Mode != "quicklook" || eventC.Path != movie {
			t.Fatalf("MOV did not load in Quick Look: %+v", eventC)
		}
		time.Sleep(2 * time.Second)
		select {
		case exit := <-c.process.done:
			t.Fatalf("MOV preview exited: %+v", exit)
		default:
		}
	}
	if err := b.process.command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if exit := waitPreview(t, b.process); exit.err == nil {
		t.Fatal("expected the killed native host to exit with an error")
	}
	restarted := p.apply(p.request(), first.path)
	if restarted.err != nil || restarted.process == nil || restarted.process == b.process {
		t.Fatalf("native restart: %+v", restarted)
	}
	event := waitPreviewReady(t, restarted.process, restarted.id)
	if event.Frame == nil || *event.Frame != *eventB.Frame {
		t.Fatalf("native restart lost the window frame: %+v -> %+v", eventB.Frame, event.Frame)
	}
	player := p.apply(p.request(), first.path, "player")
	event = waitPreviewReady(t, player.process, player.id)
	if event.Mode != "player" || event.Frame == nil || *event.Frame != *eventB.Frame {
		t.Fatalf("native player must inherit the Quick Look frame: %+v", event)
	}
	quicklook := p.apply(p.request(), second.path)
	event = waitPreviewReady(t, quicklook.process, quicklook.id)
	if event.Mode != "quicklook" || event.Frame == nil || *event.Frame != *eventB.Frame {
		t.Fatalf("Quick Look must inherit the native player frame: %+v", event)
	}
	if closeResult := p.apply(p.request(), ""); closeResult.err != nil {
		t.Fatal(closeResult.err)
	}
	if exit := waitPreview(t, restarted.process); exit.err != nil {
		t.Fatal(exit.err)
	}
}
