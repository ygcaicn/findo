package app

import (
	"context"
	"fmt"
	"math/rand"
	"slices"
	"sort"
	"testing"
	"time"
)

func TestIncrementalSortMatchesFullSortAcrossModesAndChanges(t *testing.T) {
	for mode := sortMode(0); mode < sortModeCount; mode++ {
		for _, count := range []int{0, 1, 2, 17, 1000} {
			for _, changes := range []int{0, 1, 20, count} {
				random := rand.New(rand.NewSource(123))
				var initial []fileEntry
				for index := 0; index < count; index++ {
					initial = append(initial, fileEntry{path: fmt.Sprintf("/root/%06d", index), name: fmt.Sprintf("name-%d", random.Intn(30)), size: int64(random.Intn(100)), modified: time.Unix(int64(random.Intn(50)), int64(random.Intn(1000)))})
				}
				sortFiles(initial, mode)
				previous := make([]fileSortKey, len(initial))
				for index := range initial {
					previous[index] = makeFileSortKey(&initial[index], mode)
				}
				files := append([]fileEntry(nil), initial...)
				for index := 0; index < min(changes, len(files)); index++ {
					files[index].size += 200
					files[index].modified = files[index].modified.Add(time.Hour)
					files[index].name += "-changed"
				}
				if len(files) > 20 {
					files = files[5:]
					files = append(files, fileEntry{path: "/root/new", name: "new", size: 5, modified: time.Unix(99, 1)})
				}
				random.Shuffle(len(files), func(i, j int) { files[i], files[j] = files[j], files[i] })
				want := append([]fileEntry(nil), files...)
				sort.Slice(want, func(i, j int) bool { return compareFiles(&want[i], &want[j], mode) < 0 })
				byPath := make(map[string]int, len(files))
				sortFilesIncremental(files, mode, previous, byPath)
				for index := range want {
					if files[index].path != want[index].path || byPath[files[index].path] != index {
						t.Fatalf("mode=%v n=%d changes=%d incorrect position %d", mode, count, changes, index)
					}
				}
			}
		}
	}
}

func TestUISortAndPruningDoNotMutateSharedScanSnapshot(t *testing.T) {
	root := incrementalRoot(t)
	writeFixture(t, root, "a.txt", "a")
	writeFixture(t, root, "b.txt", "bbb")
	opts, initial := scanQueryOptions(t, root)
	m := newModel(opts)
	t.Cleanup(m.cancelScan)
	t.Cleanup(m.preview.Close)
	next, _ := m.Update(initial)
	m = next.(model)
	oldPaths := make([]string, len(opts.plan.rawFiles))
	for index := range opts.plan.rawFiles {
		oldPaths[index] = opts.plan.rawFiles[index].path
	}
	m.setSort(nameAscending)
	m.pruneFiles([]string{m.files[0].path})
	var cachedPaths []string
	for _, file := range opts.plan.rawFiles {
		cachedPaths = append(cachedPaths, file.path)
	}
	if !slices.Equal(oldPaths, cachedPaths) {
		t.Fatal("UI mutation corrupted the shared scan cache")
	}
	changes := fileChanges{Paths: []string{oldPaths[0]}}
	if result := opts.plan.scanChanged(context.Background(), &changes, initial.targets); result.err != nil || len(result.files) != 2 {
		t.Fatal("shared cache was not reusable")
	}
}
