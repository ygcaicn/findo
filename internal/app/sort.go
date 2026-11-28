package app

import (
	"cmp"
	"slices"
	"strings"
)

// Keep only the active ordering key, rather than copying whole file entries.
type fileSortKey struct {
	path, name string
	primary    int64
	nanos      int32
}

func makeFileSortKey(file *fileEntry, mode sortMode) fileSortKey {
	name := file.sortName
	if name == "" {
		name = strings.ToLower(file.displayName())
	}
	key := fileSortKey{path: file.path, name: name}
	switch mode {
	case sizeAscending, sizeDescending:
		key.primary = file.size
	case modifiedAscending, modifiedDescending:
		key.primary, key.nanos = file.modified.Unix(), int32(file.modified.Nanosecond())
	}
	return key
}

func compareFiles(a, b *fileEntry, mode sortMode) int {
	switch mode {
	case sizeDescending:
		if a.size != b.size {
			return cmp.Compare(b.size, a.size)
		}
	case sizeAscending:
		if a.size != b.size {
			return cmp.Compare(a.size, b.size)
		}
	case modifiedDescending:
		if value := b.modified.Compare(a.modified); value != 0 {
			return value
		}
	case modifiedAscending:
		if value := a.modified.Compare(b.modified); value != 0 {
			return value
		}
	}
	an, bn := a.sortName, b.sortName
	if an == "" {
		an = strings.ToLower(a.displayName())
	}
	if bn == "" {
		bn = strings.ToLower(b.displayName())
	}
	if value := strings.Compare(an, bn); value != 0 {
		if mode == nameDescending {
			return -value
		}
		return value
	}
	return strings.Compare(a.path, b.path)
}

// Reuse the previous sorted run, PDQsort only changed/new keys, then merge
// backwards into a single permutation buffer: O(N + K log K), O(N + K) ints.
// Large fileEntry values move only once per permutation cycle.
func sortFilesIncremental(files []fileEntry, mode sortMode, previous []fileSortKey, byPath map[string]int) {
	order := make([]int, len(files))
	less := func(a, b int) int { return compareFiles(&files[a], &files[b], mode) }
	if len(previous) == 0 || byPath == nil {
		for index := range order {
			order[index] = index
		}
		slices.SortFunc(order, less)
	} else {
		for index := range files {
			byPath[files[index].path] = index
		}
		unchanged := 0
		changed := make([]int, 0, min(64, len(files)))
		for _, key := range previous {
			index, exists := byPath[key.path]
			if !exists || index < 0 {
				continue
			}
			byPath[key.path] = -index - 1
			if makeFileSortKey(&files[index], mode) == key {
				order[unchanged] = index
				unchanged++
			} else {
				changed = append(changed, index)
			}
		}
		for index := range files {
			if byPath[files[index].path] >= 0 {
				changed = append(changed, index)
			}
		}
		slices.SortFunc(changed, less)
		if unchanged+len(changed) != len(files) {
			for index := range order {
				order[index] = index
			}
			slices.SortFunc(order, less)
		} else {
			left, right := unchanged-1, len(changed)-1
			for destination := len(order) - 1; right >= 0; destination-- {
				if left >= 0 && less(order[left], changed[right]) > 0 {
					order[destination] = order[left]
					left--
				} else {
					order[destination] = changed[right]
					right--
				}
			}
		}
	}
	for start := range order {
		if order[start] < 0 {
			continue
		}
		if order[start] == start {
			order[start] = -start - 1
			continue
		}
		value := files[start]
		for destination := start; ; {
			source := order[destination]
			order[destination] = -source - 1
			if source == start {
				files[destination] = value
				break
			}
			files[destination] = files[source]
			destination = source
		}
	}
	if byPath != nil {
		for index := range files {
			byPath[files[index].path] = index
		}
	}
}
