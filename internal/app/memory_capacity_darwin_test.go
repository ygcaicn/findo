//go:build darwin

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Opt-in capacity probe. The default suite never allocates a large dataset.
// Counts are capped so capacity estimates do not require an OOM experiment.
func TestMemoryCapacityProbe(t *testing.T) {
	if os.Getenv("FINDO_MEMORY_PROBE") != "1" {
		t.Skip("set FINDO_MEMORY_PROBE=1")
	}
	count, _ := strconv.Atoi(os.Getenv("FINDO_MEMORY_COUNT"))
	if count < 1 || count > 2_000_000 {
		t.Fatal("FINDO_MEMORY_COUNT must be 1..2000000")
	}
	scenario := os.Getenv("FINDO_MEMORY_SCENARIO")
	stat, err := os.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	sizes := map[string]uintptr{"file_entry": unsafe.Sizeof(fileEntry{}), "presentation": unsafe.Sizeof(entryPresentation{}), "sort_key": unsafe.Sizeof(fileSortKey{}), "directory_node": unsafe.Sizeof(directoryNode{}), "indexed_info": unsafe.Sizeof(indexedFileInfo{}), "native_info": reflect.TypeOf(stat).Elem().Size()}
	root := "/Users/fixture/Program"
	catalog, err := builtinRuleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	classifiers, badges := builtinPresentation()
	presenter, err := newPresentationEngine(appConfiguration{Classifiers: classifiers, Badges: badges}, catalog)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := newQueryPlan("", catalog, findQuery{})
	if err != nil {
		t.Fatal(err)
	}
	plan.roots, plan.presentation = []scanTarget{{root: root, findRoot: root}}, presenter
	opts := options{root: root, plan: plan, catalog: catalog, presentation: presenter, icons: "emoji", targets: plan.roots}
	annotations, err := newRuleAnnotations(catalog, plan.roots, plan)
	if err != nil {
		t.Fatal(err)
	}
	debug.FreeOSMemory()
	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)
	var result scanResult
	var inventory *indexSession
	now := time.Now()
	if scenario == "index" {
		node := &directoryNode{info: &indexedFileInfo{name: "Program", mode: fs.ModeDir | 0o755, modified: now}, children: map[string]*directoryNode{}}
		for index := 0; index < count; index++ {
			relative := fmt.Sprintf("repository-%04d/node_modules/package-%03d/assets/capture-%09d.jpg", index/4096, index%128, index)
			parent, absolute := node, root
			parts := strings.Split(relative, "/")
			for position, name := range parts {
				absolute = filepath.Join(absolute, name)
				if parent.children[name] == nil {
					mode, size := fs.FileMode(0o644), int64(1024)
					if position < len(parts)-1 {
						mode, size = fs.ModeDir|0o755, 4096
					}
					info := &indexedFileInfo{name: strings.Clone(name), mode: mode, size: size, modified: now, device: 1, inode: uint64(index + 1)}
					child := &directoryNode{info: info}
					if info.IsDir() {
						child.children = map[string]*directoryNode{}
					}
					parent.children[info.name] = child
				}
				parent = parent.children[name]
			}
		}
		inventory = &indexSession{ctx: context.Background(), roots: []string{root}, trees: map[string]*directoryNode{root: node}, volumes: map[string]string{}, mustBuild: map[string]bool{}, loaded: true, initialized: true}
		inventory.attach(&opts)
		result = plan.scanChanged(context.Background(), &fileChanges{}, nil)
	} else if scenario == "actual" {
		root = incrementalRoot(t)
		for index := 0; index < count; index++ {
			if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("capture-%09d.jpg", index)), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		opts, _, err = parseOptions([]string{root}, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		plan = opts.plan
		debug.FreeOSMemory()
		runtime.ReadMemStats(&baseline)
		result = plan.scan(context.Background())
	} else {
		files := make([]fileEntry, count)
		presentation := presenter.session()
		for index := range files {
			name := fmt.Sprintf("capture-%09d.jpg", index)
			path := fmt.Sprintf("%s/repository-%04d/node_modules/package-%03d/assets/%s", root, index/4096, index%128, name)
			files[index] = fileEntry{path: path, name: name, size: 1024, modified: now,
				info: &indexedFileInfo{name: name, size: 1024, mode: 0o644, modified: now, device: 1, inode: uint64(index + 1)}}
			annotations.apply(&files[index], now)
			presentation.apply(context.Background(), &files[index], now)
		}
		finalizePresentations(files)
		result = scanResult{files: files, targets: plan.roots}
		plan.rawFiles, plan.rawValid = files, true
	}
	if result.err != nil || len(result.files) != count {
		t.Fatalf("probe dataset: %d %v", len(result.files), result.err)
	}
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	next, _ := m.Update(result)
	m = next.(model)
	debug.FreeOSMemory()
	var stable runtime.MemStats
	runtime.ReadMemStats(&stable)
	var refreshed scanResult
	if inventory != nil {
		refreshed = plan.scanChanged(context.Background(), &fileChanges{}, plan.roots)
	} else {
		refreshed = scanResult{files: append([]fileEntry(nil), m.files...), targets: result.targets, materialized: true}
		plan.rawFiles = refreshed.files
	}
	prepared := m.prepareLiveResult(refreshed, 1, false)
	debug.FreeOSMemory()
	var inflight runtime.MemStats
	runtime.ReadMemStats(&inflight)
	var usage syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	pathBytes := 0
	for index := range m.files {
		pathBytes += len(m.files[index].path)
	}
	report := map[string]any{"scenario": scenario, "files": count, "sizes": sizes, "average_path_bytes": float64(pathBytes) / float64(count),
		"stable_heap_bytes": stable.HeapAlloc - baseline.HeapAlloc, "stable_bytes_per_file": float64(stable.HeapAlloc-baseline.HeapAlloc) / float64(count),
		"refresh_retained_heap_bytes": inflight.HeapAlloc - baseline.HeapAlloc, "refresh_retained_bytes_per_file": float64(inflight.HeapAlloc-baseline.HeapAlloc) / float64(count),
		"process_peak_rss_bytes": usage.Maxrss}
	data, _ := json.Marshal(report)
	t.Log(string(data))
	runtime.KeepAlive(m)
	runtime.KeepAlive(prepared)
	runtime.KeepAlive(plan)
	runtime.KeepAlive(inventory)
}
