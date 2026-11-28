package app

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func postFilterFixture(t *testing.T) (string, string, string, string) {
	t.Helper()
	root := incrementalRoot(t)
	t.Setenv("HOME", t.TempDir())
	large := writeFixture(t, root, "Large.app/Contents/binary", "")
	if err := os.Truncate(large.path, (3<<30)+17); err != nil {
		t.Fatal(err)
	}
	small := writeFixture(t, root, "Small.app/Contents/binary", "small app")
	plugin := writeFixture(t, root, "Large.app/Plugin.app/data", "plugin")
	return root, filepath.Dir(filepath.Dir(large.path)), filepath.Dir(filepath.Dir(small.path)), filepath.Dir(plugin.path)
}

func modelPaths(m model) []string {
	var paths []string
	for rank := 0; rank < m.visibleCount(); rank++ {
		if file, ok := m.fileAtRank(rank); ok {
			paths = append(paths, file.path)
		}
	}
	return paths
}

func assertModelPaths(t *testing.T, m model, want []string) {
	t.Helper()
	var files []fileEntry
	for _, path := range modelPaths(m) {
		files = append(files, fileEntry{path: path})
	}
	assertScanPaths(t, scanResult{files: files}, want)
}

func applyPostFilter(t *testing.T, m *model, query string) {
	t.Helper()
	m.query = query
	m.filterVisible("")
	if m.searchError != nil {
		t.Fatal(m.searchError)
	}
	if m.rows != nil {
		ids, err := m.rows.orderedIDs(context.Background(), m.sort, m.searchFilter, nil)
		if err != nil {
			t.Fatal(err)
		}
		m.rowOrder = newRowOrder(ids)
	}
}

func TestNativeSizeBecomesEditableInitialFilter(t *testing.T) {
	root, large, small, plugin := postFilterFixture(t)
	for _, paged := range []bool{false, true} {
		opts, _, err := parseOptions([]string{root, "-type", "d", "-path", "*.app", "-maxdepth", "2", "-size", "+2G"}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if containsString(opts.find.expression, "-size") || !strings.Contains(opts.initialQuery, "size:+2G") {
			t.Fatalf("size not deferred: native=%v initial=%s", opts.find.expression, opts.initialQuery)
		}
		opts.paged = paged
		m := newModel(opts)
		result := m.scanCommand()().(scanResult)
		if result.err != nil {
			t.Fatal(result.err)
		}
		next, _ := m.Update(result)
		m = next.(model)
		assertModelPaths(t, m, []string{large})
		applyPostFilter(t, &m, "size:-1G")
		assertModelPaths(t, m, []string{small, plugin})
		// Changing the filter must use saved candidates, including a child
		// hidden by its parent before the parent failed the new size filter.
		writeFixture(t, root, "Unscanned.app/data", "not scanned")
		applyPostFilter(t, &m, "")
		assertModelPaths(t, m, []string{large, small})
		if m.scanning {
			t.Fatal("filtering restarted discovery")
		}
		m.cancelScan()
		m.preview.Close()
		if m.rows != nil {
			m.rows.Close()
		}
		os.RemoveAll(filepath.Join(root, "Unscanned.app"))
	}
}

func TestPostSizeFilterKeepsNativeAndQueryBranchGuards(t *testing.T) {
	root, large, small, _ := postFilterFixture(t)
	library := writeFixture(t, root, "deep/modules/lib.SO", "")
	if err := os.Truncate(library.path, 2<<20); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{root, "(", "-type", "d", "-path", "*.app", "-size", "+2G", ")", "-o", "(", "-type", "f", "-iname", "*.so", "-size", "+1M", ")"},
		{root, "-q", "(type:d path:*.app maxdepth:2 size:+2G) or (type:f iname:*.so size:+1M)"},
	} {
		opts, _, err := parseOptions(args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		m := newModel(opts)
		result := m.scanCommand()().(scanResult)
		if result.err != nil {
			t.Fatal(result.err)
		}
		next, _ := m.Update(result)
		m = next.(model)
		assertModelPaths(t, m, []string{large, library.path})
		applyPostFilter(t, &m, "")
		assertModelPaths(t, m, []string{large, small, library.path})
		m.cancelScan()
		m.preview.Close()
	}
}

func TestSizeFilterCandidatesSurviveBothIndexModes(t *testing.T) {
	root, large, small, plugin := postFilterFixture(t)
	for _, mode := range []string{"--index", "--index-root"} {
		path := filepath.Join(t.TempDir(), "candidates.fo")
		args := []string{root, mode, path, "-type", "d", "-path", "*.app", "-maxdepth", "2", "-size", "+2G"}
		opts, session := openTestIndex(t, args...)
		result := opts.plan.scan(context.Background())
		assertScanPaths(t, result, []string{large, small, plugin})
		if err := session.Close(); err != nil {
			t.Fatal(err)
		}
		opts, _ = openTestIndex(t, args...)
		m := newModel(opts)
		result = m.scanCommand()().(scanResult)
		if result.err != nil {
			t.Fatal(result.err)
		}
		next, _ := m.Update(result)
		m = next.(model)
		assertModelPaths(t, m, []string{large})
		applyPostFilter(t, &m, "")
		assertModelPaths(t, m, []string{large, small})
		m.cancelScan()
		m.preview.Close()
	}
}

func TestPagedSizeFilterCacheRetainsCoveredCandidates(t *testing.T) {
	root, large, small, plugin := postFilterFixture(t)
	path := filepath.Join(t.TempDir(), "candidates.fo")
	args := []string{root, "--index", path, "-type", "d", "-path", "*.app", "-maxdepth", "2", "-size", "+2G"}
	for range 2 {
		opts, session := openTestIndex(t, args...)
		opts.paged = true
		m := newModel(opts)
		result := m.scanCommand()().(scanResult)
		if result.err != nil {
			t.Fatal(result.err)
		}
		next, _ := m.Update(result)
		m = next.(model)
		assertModelPaths(t, m, []string{large})
		applyPostFilter(t, &m, "size:-1G")
		assertModelPaths(t, m, []string{small, plugin})
		if err := session.Close(); err != nil {
			t.Fatal(err)
		}
		m.cancelScan()
		m.preview.Close()
		m.rows.Close()
	}
}
