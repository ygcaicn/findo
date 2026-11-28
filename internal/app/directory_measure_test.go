package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirectoryStreamPreservesLogicalSizesAndTimes(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, ".venv/pyvenv.cfg", "cfg")
	file := writeFixture(t, root, ".venv/lib/space and\nnewline.bin", "12345")
	if err := os.Link(file.path, filepath.Join(root, ".venv/lib/hardlink")); err != nil {
		t.Fatal(err)
	}
	external := writeFixture(t, t.TempDir(), "outside", "must not count")
	if err := os.Symlink(external.path, filepath.Join(root, ".venv/lib/link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(root, ".venv/lib/cycle")); err != nil {
		t.Fatal(err)
	}
	sparse := writeFixture(t, root, ".venv/lib/sparse", "")
	if err := os.Truncate(sparse.path, (1<<30)+1); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(2000000000, 123456789)
	if err := os.Chtimes(file.path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	want, err := readDirectoryNode(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	for _, ignoreIndex := range []bool{false, true} {
		t.Run(fmt.Sprint("ignoreIndex=", ignoreIndex), func(t *testing.T) {
			ctx := context.Background()
			if ignoreIndex {
				index := writeFixture(t, root, ".venv/index.fo", "index must not count")
				ctx = context.WithValue(ctx, indexIgnoreKey{}, func(path string) bool { return path == index.path })
				// Creating the index also changes its parent directory timestamp.
				want, err = readDirectoryNode(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
			}
			ctx = context.WithValue(ctx, directorySummaryKey{}, true)
			session, err := newDirectoryMeasurements(ctx, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			size, modified, err := session.measure(ctx, root)
			if err != nil || size != want.size || !modified.Equal(want.modified) {
				t.Fatalf("streaming differs from inventory: size=%d/%d time=%v/%v err=%v", size, want.size, modified, want.modified, err)
			}
			if size != (1<<30)+14 || len(session.roots) != 0 || len(session.summaries) != 3 {
				t.Fatalf("must cache directory totals, count hardlinks and exclude symlinks: size=%d inventory=%d summaries=%d", size, len(session.roots), len(session.summaries))
			}
		})
	}
}

func TestDirectoryStreamReusesCompletedChildSummaries(t *testing.T) {
	root := incrementalRoot(t)
	child := filepath.Join(root, "child")
	writeFixture(t, root, "child/file.bin", "123")
	writeFixture(t, root, "other/file.bin", "12345")
	ctx := context.WithValue(context.Background(), directorySummaryKey{}, true)
	session, _ := newDirectoryMeasurements(ctx, nil, nil)
	if _, _, err := session.measure(ctx, child); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(child, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(child, 0o700) })
	if size, _, err := session.measure(ctx, root); err != nil || size != 8 {
		t.Fatalf("parent must reuse its already measured child: size=%d err=%v", size, err)
	}
}

func TestDirectoryStreamCancellationAndReadFailure(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "first/file.bin", "123")
	ctx, cancel := context.WithCancel(context.Background())
	_, err := measureDirectoryStream(ctx, root, nil, func(string, directorySize) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("streaming must stop after cancellation: %v", err)
	}
	if _, err := measureDirectoryStream(context.Background(), filepath.Join(root, "missing"), nil, nil); !os.IsNotExist(err) {
		t.Fatalf("missing roots must fail: %v", err)
	}
	if os.Geteuid() != 0 {
		blocked := filepath.Join(root, "first")
		if err := os.Chmod(blocked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(blocked, 0o700) })
		if _, err := measureDirectoryStream(context.Background(), root, nil, nil); !os.IsPermission(err) {
			t.Fatalf("unreadable subtrees must not return a successful partial total: %v", err)
		}
	}
}

func TestDirectoryRuleSummaryAndLiveInventoryAgree(t *testing.T) {
	root := incrementalRoot(t)
	t.Setenv("HOME", t.TempDir())
	writeFixture(t, root, "project/.venv/pyvenv.cfg", "cfg")
	writeFixture(t, root, "project/.venv/lib/data", "12345")
	writeFixture(t, root, "project/node_modules/pkg/data", "123456")
	for _, watch := range []bool{false, true} {
		args := []string{root, "-q", "(rule:venv or rule:node_modules) size:+5c"}
		if watch {
			args = append(args, "--auto-refresh")
		}
		opts, _, err := parseOptions(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		m := newModel(opts)
		result := m.scanCommand()().(scanResult)
		m.cancelScan()
		m.preview.Close()
		assertScanPaths(t, result, []string{filepath.Join(root, "project/.venv"), filepath.Join(root, "project/node_modules")})
		if result.bytes != 14 || (len(opts.plan.measurements) != 0) != watch {
			t.Fatalf("watch=%v: sizes=%d retained inventories=%d", watch, result.bytes, len(opts.plan.measurements))
		}
	}
}

// Set FINDO_BENCH_DIRECTORY to compare backends on an existing directory.
// Otherwise use a representative dependency tree created outside the timer.
func BenchmarkDirectoryMeasurement(b *testing.B) {
	root := os.Getenv("FINDO_BENCH_DIRECTORY")
	if root == "" {
		root = incrementalRoot(b)
		for directory := 0; directory < 100; directory++ {
			path := filepath.Join(root, fmt.Sprintf("package-%03d", directory))
			if err := os.Mkdir(path, 0o700); err != nil {
				b.Fatal(err)
			}
			for file := 0; file < 100; file++ {
				if err := os.WriteFile(filepath.Join(path, fmt.Sprintf("file-%03d", file)), []byte("dependency contents"), 0o600); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	for _, summaryOnly := range []bool{false, true} {
		name := "inventory"
		if summaryOnly {
			name = "summary"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			ctx := context.WithValue(context.Background(), directorySummaryKey{}, summaryOnly)
			var size int64
			for index := 0; index < b.N; index++ {
				session, _ := newDirectoryMeasurements(ctx, nil, nil)
				var err error
				size, _, err = session.measure(ctx, root)
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(size), "logical-B")
		})
	}
}
