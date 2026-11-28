//go:build cgo

package app

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestDirectoryPreviewPrecedesSizesAndSurvivesCancellation(t *testing.T) {
	for _, cancelAfterPreview := range []bool{false, true} {
		name := "complete"
		if cancelAfterPreview {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", t.TempDir())
			writeFixture(t, root, "First.app/Contents/binary", "123")
			writeFixture(t, root, "Second.app/Contents/binary", "12345")
			opts, _, err := parseOptions([]string{root, "-q", "type:d maxdepth:1"}, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			m := newModel(opts)
			defer m.cancelScan()
			defer m.preview.Close()
			store, err := openSQLiteList()
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			writer, err := store.writer(m.scanCtx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { writer.tx.Rollback(); writer.insert.Close() }()
			collector := &scanPreviewCollector{progress: m.scanProgress, writer: writer, ctx: m.scanCtx}
			m.scanProgress.registerScanStore(store)
			pending := map[string]bool{}
			measured := map[string]int64{}
			var firstID uint32
			writer.observe = func(file fileEntry) error {
				if file.size < 0 {
					pending[file.path] = true
				} else {
					if len(pending) != 3 || firstID == 0 {
						t.Fatal("recursive measurement began before publishing every directory")
					}
					if len(measured) == 0 && file.path == root {
						t.Fatal("the root must not block child size updates")
					}
					measured[file.path] = file.size
				}
				if err := collector.append(file); err != nil {
					return err
				}
				if file.size >= 0 {
					return collector.checkpoint()
				}
				return nil
			}
			writer.checkpoint = func() error {
				if err := collector.checkpoint(); err != nil {
					return err
				}
				m.applyScanPreview()
				view := ansi.Strip(m.View())
				if m.visibleCount() != 3 || !strings.Contains(view, "First.app") || !strings.Contains(view, "Second.app") || !strings.Contains(view, "—") {
					t.Fatalf("initial directory list must show pending sizes: %s", view)
				}
				if count, bytes, _ := store.statistics(); count != 3 || bytes != 0 {
					t.Fatalf("pending sizes must not reduce totals: %d %d", count, bytes)
				}
				firstID, err = store.idForPath(context.Background(), filepath.Join(root, "First.app"))
				if cancelAfterPreview {
					m.cancelScan()
				}
				return err
			}
			result := opts.plan.scan(context.WithValue(m.scanCtx, sqliteSinkKey{}, writer))
			if cancelAfterPreview {
				if !errors.Is(result.err, context.Canceled) || len(measured) != 0 {
					t.Fatalf("cancel must stop size measurement: %+v %v", result, measured)
				}
				if file, err := store.get(context.Background(), firstID); err != nil || file.size != -1 {
					t.Fatalf("cancel must retain the published directory list: %+v %v", file, err)
				}
				return
			}
			if result.err != nil || result.skipped != 0 || len(measured) != 3 {
				t.Fatalf("measurement failed: %+v %v", result, measured)
			}
			file, err := store.get(context.Background(), firstID)
			if err != nil || file.size != 3 || measured[root] != 8 {
				t.Fatalf("sizes must update the same rows: %+v %v %v", file, measured, err)
			}
			if count, bytes, _ := store.statistics(); count != 1 || bytes != 8 {
				t.Fatalf("completed sizes must retain parent coverage: %d %d", count, bytes)
			}
		})
	}
}

func TestDirectorySizeQueryDoesNotPublishUnverifiedCandidates(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "small/file", "123")
	writeFixture(t, root, "large/file", "12345678")
	opts, _, err := parseOptions([]string{root, "-q", "type:d mindepth:1 maxdepth:1 !size:-5c"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	opts.paged = true
	m := newModel(opts)
	defer m.cancelScan()
	defer m.preview.Close()
	result := m.scanCommand()().(scanResult)
	if result.err != nil {
		t.Fatal(result.err)
	}
	defer result.store.Close()
	if result.order.count != 1 {
		t.Fatalf("unmeasured directories passed the list filter: %d", result.order.count)
	}
	id, _ := result.order.at(0)
	file, err := result.store.get(context.Background(), id)
	if err != nil || file.name != "large" || file.size != 8 {
		t.Fatalf("size filter must use verified recursive sizes: %+v %v", file, err)
	}
	if count, _, _ := result.store.statistics(); count != 2 {
		t.Fatalf("nonmatching candidates were discarded: %d", count)
	}
}
