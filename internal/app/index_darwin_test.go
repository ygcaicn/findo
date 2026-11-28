//go:build darwin && cgo

package app

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func writeExternalIndexFixture(t *testing.T, path, contents string) {
	t.Helper()
	command := exec.Command("/bin/sh", "-c", `printf '%s' "$2" > "$1"`, "findo-index-test", path, contents)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("external fixture: %s %v", output, err)
	}
}

func TestIndexReplaysChangesAfterReopen(t *testing.T) {
	root := nativeWatchTempDir(t)
	old := writeFixture(t, root, "old.txt", "old")
	hidden := writeFixture(t, root, "hidden.bin", "old")
	path := filepath.Join(root, "checkpoint.fo")
	opts, session := openTestIndex(t, root, "--index-root", path, "-q", ".txt")
	assertScanPaths(t, opts.plan.scan(context.Background()), []string{old.path})
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	meta, err := indexHeader(path)
	if err != nil || meta.Cursor == 0 {
		t.Fatal("index has no replay cursor")
	}
	added := filepath.Join(root, "added.txt")
	writeExternalIndexFixture(t, added, "added")
	writeExternalIndexFixture(t, hidden.path, "updated hidden contents")
	if output, err := exec.Command("/bin/rm", old.path).CombinedOutput(); err != nil {
		t.Fatalf("remove fixture: %s %v", output, err)
	}
	loaded, reused := openTestIndex(t, "--index-root", path, "-q", ".txt")
	watcher, err := newLiveWatcher(loaded)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(watcher.Close)
	if watcher.since != meta.Cursor {
		t.Fatalf("watch cursor=%d want=%d", watcher.since, meta.Cursor)
	}
	initial := loaded.plan.scan(context.Background())
	assertScanPaths(t, initial, []string{old.path})
	deadline := time.NewTimer(12 * time.Second)
	defer deadline.Stop()
	for {
		messages := make(chan any, 1)
		go func() { messages <- watcher.command()() }()
		select {
		case message := <-messages:
			change := message.(watchChangeMsg)
			if change.err != nil {
				t.Fatal(change.err)
			}
			result := loaded.plan.scanChanged(context.Background(), &change.changes, loaded.targets)
			if result.err != nil {
				t.Fatal(result.err)
			}
			if len(result.files) != 1 || result.files[0].path != added {
				continue
			}
			if reused.trees[root].children["hidden.bin"].size != int64(len("updated hidden contents")) {
				continue
			}
			watcher.Close()
			if err := reused.Close(); err != nil {
				t.Fatal(err)
			}
			_, trees, err := loadIndex(context.Background(), path)
			if err != nil || trees[root].children["old.txt"] != nil || trees[root].children["added.txt"] == nil {
				t.Fatal("replayed changes were not saved")
			}
			return
		case <-deadline.C:
			t.Fatal("persisted FSEvents history was not replayed")
		}
	}
}

func TestIndexNativeWatchIgnoresOwnSave(t *testing.T) {
	root := nativeWatchTempDir(t)
	writeFixture(t, root, "one.txt", "data")
	path := filepath.Join(root, "inside.fo")
	opts, session := openTestIndex(t, root, "--index-root", path)
	opts.plan.scan(context.Background())
	source, err := newNativeWatchFrom([]string{root}, ^uint64(0), true)
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()
	if err := session.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	signal := filepath.Join(root, "external.txt")
	writeExternalIndexFixture(t, signal, "signal")
	changes := waitNativeChanges(t, source, signal)
	if !changes.Rescan && !slices.Contains(changes.Paths, signal) {
		t.Fatal("external writes were suppressed")
	}
	for _, changed := range changes.Paths {
		if session.ignores(changed) {
			t.Fatalf("index save fed back into its watcher: %s", changed)
		}
	}
}
