//go:build darwin && cgo

package app

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func waitNativeChanges(t *testing.T, source nativeWatch, path string) fileChanges {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatalf("no FSEvents event for %s", path)
		case <-ticker.C:
			changes, err := source.poll()
			if err != nil {
				t.Fatal(err)
			}
			if changes.Rescan {
				return changes
			}
			for _, changed := range changes.Paths {
				if changed == path {
					return changes
				}
			}
		}
	}
}

// Darwin's usual temporary directory may be excluded by fseventsd. Keep the
// native fixture on the workspace volume and remove only our own directory.
func nativeWatchTempDir(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp(".", ".findo-watch-test-")
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

func TestNativeWatchCreateModifyRenameAndDelete(t *testing.T) {
	root := nativeWatchTempDir(t)
	source, err := newNativeWatch([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()
	file := writeFixture(t, root, "new.txt", "created")
	waitNativeChanges(t, source, file.path)
	writeFixture(t, root, "new.txt", "modified contents")
	waitNativeChanges(t, source, file.path)
	renamed := filepath.Join(root, "renamed.txt")
	if err := os.Rename(file.path, renamed); err != nil {
		t.Fatal(err)
	}
	waitNativeChanges(t, source, renamed)
	if err := os.Remove(renamed); err != nil {
		t.Fatal(err)
	}
	waitNativeChanges(t, source, renamed)
}

func TestLiveWatcherCoalescesAndCloseUnblocksWait(t *testing.T) {
	root := nativeWatchTempDir(t)
	watcher, err := newLiveWatcher(options{root: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(watcher.Close)
	command := watcher.command()
	results := make(chan any, 1)
	go func() { results <- command() }()
	for _, name := range []string{"one.txt", "two.txt", "three.txt"} {
		writeFixture(t, root, name, "new")
	}
	select {
	case msg := <-results:
		changes := msg.(watchChangeMsg)
		if changes.err != nil || !changes.changes.Rescan && len(changes.changes.Paths) < 3 {
			t.Fatalf("events were not coalesced: %+v", changes)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("live watcher did not deliver changes")
	}
	go func() { results <- watcher.command()() }()
	watcher.Close()
	watcher.Close()
	select {
	case <-results:
	case <-time.After(time.Second):
		t.Fatal("close did not unblock the waiting command")
	}
}

type observedLiveModel struct {
	model
	observations chan []string
}

func (m observedLiveModel) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	next, command := m.model.Update(message)
	m.model = next.(model)
	switch message.(type) {
	case scanResult, liveScanResult:
		var paths []string
		for rank := 0; rank < m.visibleCount(); rank++ {
			if file, ok := m.fileAtRank(rank); ok {
				paths = append(paths, file.path)
			}
		}
		select {
		case m.observations <- paths:
		default:
		}
	}
	return m, command
}

func TestLiveEventsUpdateRunningModel(t *testing.T) {
	root := nativeWatchTempDir(t)
	original := writeFixture(t, root, "original.txt", "original")
	opts, _, err := parseOptions([]string{root, "--auto-refresh", "-q", ".txt size:+2c"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	initial := newModel(opts)
	t.Cleanup(initial.cancelScan)
	t.Cleanup(initial.preview.Close)
	initial.watcher, err = newLiveWatcher(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(initial.watcher.Close)
	observations := make(chan []string, 32)
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	program := tea.NewProgram(observedLiveModel{model: initial, observations: observations},
		tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	defer program.Kill()
	finished := make(chan error, 1)
	go func() {
		_, err := program.Run()
		finished <- err
	}()
	wait := func(want ...string) {
		t.Helper()
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case err := <-finished:
				t.Fatalf("program exited before update: %v", err)
			case paths := <-observations:
				slices.Sort(paths)
				slices.Sort(want)
				if slices.Equal(paths, want) {
					return
				}
			case <-deadline.C:
				t.Fatalf("live model did not reach %v", want)
			}
		}
	}
	wait(original.path)
	added := writeFixture(t, root, "added.txt", "new")
	wait(original.path, added.path)
	writeFixture(t, root, original.name, "x")
	wait(added.path)
	if err := os.Rename(added.path, filepath.Join(root, "renamed.bin")); err != nil {
		t.Fatal(err)
	}
	wait()
	program.Send(runes("q"))
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("program failed to close its watcher on quit")
	}
}

func TestAutoRefreshToggleReconcilesChangesWhileDisabled(t *testing.T) {
	root := nativeWatchTempDir(t)
	original := writeFixture(t, root, "original.txt", "original")
	m := newModel(options{root: root})
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	next, _ := m.Update(scanResult{files: []fileEntry{original}})
	m = next.(model)
	for _, name := range []string{"added.txt", "later.txt"} {
		added := writeFixture(t, root, name, "created while disabled")
		next, command := m.handleKey(runes("R"))
		m = next.(model)
		if !m.opts.autoRefresh || m.watcher == nil || command == nil {
			t.Fatal("R did not enable the watcher")
		}
		watcher := m.watcher
		t.Cleanup(watcher.Close)
		t.Cleanup(m.cancelScan)
		batch := command().(tea.BatchMsg)
		result := liveCommandResult(t, batch[1])
		next, _ = m.Update(result)
		m = next.(model)
		if m.scanning {
			t.Fatal("reconciliation did not finish")
		}
		if _, exists := m.pathIndex[added.path]; !exists {
			t.Fatal("enabling failed to discover a file created while disabled")
		}
		m = press(m, runes("R"))
		if m.opts.autoRefresh || m.watcher != nil || watcher.ctx.Err() == nil {
			t.Fatal("R did not close the watcher")
		}
	}
}
