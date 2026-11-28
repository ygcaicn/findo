package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func fakeModelWatcher(t *testing.T) *liveWatcher {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	watcher := &liveWatcher{ctx: ctx, cancel: cancel}
	t.Cleanup(watcher.Close)
	return watcher
}

func TestDisableAutoRefreshStopsWatcherAndIgnoresQueuedMessages(t *testing.T) {
	m := fixtureModel(t)
	m.opts.autoRefresh = true
	old := fakeModelWatcher(t)
	m.watcher = old
	m.watchPending.Rescan = true
	m = press(m, runes("R"))
	if m.opts.autoRefresh || m.watcher != nil || !m.watchPending.empty() || old.ctx.Err() == nil {
		t.Fatal("disabling must stop the stream and clear pending work")
	}
	stale := watchChangeMsg{watcher: old, err: errors.New("old stream failed")}
	next, cmd := m.Update(stale)
	m = next.(model)
	if cmd != nil || m.statusErr || m.watchError != nil {
		t.Fatal("a queued error from a stopped stream changed the model")
	}
	m.opts.autoRefresh = true
	m.watcher = fakeModelWatcher(t)
	current := m.watcher
	next, cmd = m.Update(stale)
	m = next.(model)
	if cmd != nil || m.watcher != current || m.watchError != nil {
		t.Fatal("an old stream error closed the replacement watcher")
	}
	next, cmd = m.Update(watchChangeMsg{watcher: old, changes: fileChanges{Rescan: true}})
	m = next.(model)
	if cmd != nil || m.scanning || !m.watchPending.empty() {
		t.Fatal("a queued event from an old stream triggered a refresh")
	}
}

func TestManualRefreshLeavesAutoRefreshDisabled(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("r"))
	t.Cleanup(m.cancelScan)
	if !m.scanning || !m.manualRefreshing || m.opts.autoRefresh || m.watcher != nil {
		t.Fatal("manual refresh changed the automatic refresh preference")
	}
}

func TestAutoRefreshShortcutIsTextDuringSearchAndIgnoredInPaste(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R"), Paste: true})
	if m.opts.autoRefresh || m.watcher != nil {
		t.Fatal("pasted text enabled automatic refresh")
	}
	m = press(m, runes("/R"))
	if !m.searching || m.query != "R" || m.opts.autoRefresh || m.watcher != nil {
		t.Fatal("R in a search must remain query text")
	}
}

func liveCommandResult(t *testing.T, cmd tea.Cmd) liveScanResult {
	t.Helper()
	if cmd == nil {
		t.Fatal("refresh was not scheduled")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("expected refresh and activity tick")
	}
	return batch[0]().(liveScanResult)
}

func TestLiveRefreshDefersFileOperationsAndQueuesLaterEvents(t *testing.T) {
	m := fixtureModel(t)
	m.watcher = fakeModelWatcher(t)
	m.watchPending = fileChanges{Paths: []string{m.files[0].path}}
	for _, operation := range []string{"collect", "trash", "restore"} {
		m.collecting, m.trashing, m.restoring = operation == "collect", operation == "trash", operation == "restore"
		if cmd := m.startLiveRefresh(); cmd != nil || m.watchPending.empty() || m.scanning {
			t.Fatalf("refresh started during %s", operation)
		}
	}
	m.collecting, m.trashing, m.restoring = false, false, false
	first := liveCommandResult(t, m.startLiveRefresh())
	if !m.scanning || !m.watchPending.empty() {
		t.Fatal("first refresh did not consume pending events")
	}
	added := writeFixture(t, m.opts.root, "new.txt", "new")
	m.watchPending.merge(fileChanges{Paths: []string{added.path}})
	if cmd := m.startLiveRefresh(); cmd != nil {
		t.Fatal("parallel refresh was scheduled")
	}
	next, cmd := m.Update(first)
	m = next.(model)
	if !m.scanning || !m.watchPending.empty() || cmd == nil {
		t.Fatal("events received during scan were not scheduled after completion")
	}
}

func TestLiveRefreshPreservesSearchFocusAndNoticeAndDropsReplacedSelection(t *testing.T) {
	m := fixtureModel(t)
	m.query, m.querySaved, m.searching = ".mp4", "tiny", true
	m.searchCursor = len(m.query)
	m.rebuildVisible("")
	focus := m.focusedPath()
	m.selected[focus] = true
	other := m.files[len(m.files)-1]
	m.selected[other.path] = true
	if err := os.Rename(other.path, other.path+".old"); err != nil {
		t.Fatal(err)
	}
	replacement := writeFixture(t, filepath.Dir(other.path), other.name, "replacement")
	files := append([]fileEntry(nil), m.files...)
	for index := range files {
		if files[index].path == other.path {
			files[index] = replacement
		}
	}
	m.scanning, m.liveRefreshing = true, true
	m.status, m.statusNotice = "operation completed", true
	m.applyLiveScan(scanResult{files: files})
	if !m.searching || m.query != ".mp4" || m.querySaved != "tiny" || m.searchCursor != len(m.query) || m.focusedPath() != focus {
		t.Fatal("refresh disturbed search input or focus")
	}
	if !m.selected[focus] || m.selected[other.path] {
		t.Fatal("selection must survive only for the same file identity")
	}
	if m.status != "operation completed" || !m.statusNotice || m.scanning {
		t.Fatal("refresh erased the operation notice")
	}
}

func TestLiveRefreshFailureAndCancellationPreserveResults(t *testing.T) {
	for _, result := range []scanResult{
		{err: errors.New("permission denied")},
		{skipped: 1, firstErr: errors.New("unreadable subtree")},
		{err: context.Canceled},
	} {
		m := fixtureModel(t)
		before := len(m.files)
		m.scanning = true
		m.applyLiveScan(result)
		if len(m.files) != before || m.scanning {
			t.Fatal("failed refresh discarded the previous list")
		}
		if errors.Is(result.err, context.Canceled) {
			if !m.watchPaused {
				t.Fatal("Esc must pause automatic refresh until r")
			}
		} else if !m.statusErr {
			t.Fatal("refresh failure was hidden")
		}
	}
}

func TestLiveRefreshPrunesRemovedSelectionAndKeepsOperationTotals(t *testing.T) {
	m := fixtureModel(t)
	removed := m.files[0].path
	m.selected[removed] = true
	m.trashedCount, m.trashedBytes = 3, 42
	m.collectedCount, m.collectedBytes = 2, 21
	m.applyLiveScan(scanResult{files: append([]fileEntry(nil), m.files[1:]...)})
	if m.selected[removed] || m.trashedCount != 3 || m.trashedBytes != 42 || m.collectedCount != 2 || m.collectedBytes != 21 {
		t.Fatal("external changes must not affect file-operation totals")
	}
}

func TestLiveEventsDuringInitialScanAreReconciled(t *testing.T) {
	m := fixtureModel(t)
	m.watcher = fakeModelWatcher(t)
	m.scanning = true
	next, _ := m.Update(watchChangeMsg{changes: fileChanges{Paths: []string{m.files[0].path}}})
	m = next.(model)
	if m.watchPending.empty() || m.liveRefreshing {
		t.Fatal("events during the initial scan must be queued")
	}
	next, cmd := m.Update(scanResult{files: append([]fileEntry(nil), m.files...)})
	m = next.(model)
	if !m.liveRefreshing || !m.watchPending.empty() || cmd == nil {
		t.Fatal("queued events were lost when initial discovery finished")
	}
}

func TestOwnFileOperationQueuesDeltaBeforeNativeEventArrives(t *testing.T) {
	root := incrementalRoot(t)
	removed := writeFixture(t, root, "removed.txt", "x")
	keep := writeFixture(t, root, "keep.txt", "x")
	opts, initial := scanQueryOptions(t, root, "-q", ".txt")
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	m.files, m.scanning = initial.files, false
	m.rebuildVisible("")
	m.watcher = fakeModelWatcher(t)
	if err := os.Remove(removed.path); err != nil {
		t.Fatal(err)
	}
	m.trashing = true
	next, cmd := m.Update(trashResult{removed: []string{removed.path}})
	m = next.(model)
	result := liveCommandResult(t, cmd)
	if !m.scanning || !result.result.partial {
		t.Fatal("own operation must schedule a path delta")
	}
	m.applyLiveScan(result.result)
	if len(m.files) != 1 || m.files[0].path != keep.path {
		t.Fatal("cached matches resurrected a file removed by the application")
	}
}
