//go:build cgo

package app

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"sort"
	"testing"
	"time"
)

// Real SQLite rows plus findo's real rank/select, cache and result application.
// Opt-in because the database occupies gigabytes on disk.
func TestSQLiteTenMillionInteraction(t *testing.T) {
	if os.Getenv("FINDO_SQLITE_PROBE") != "1" {
		t.Skip("set FINDO_SQLITE_PROBE=1")
	}
	store, err := openSQLiteList()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	started := time.Now()
	sample := fileEntry{path: "/Users/fixture/Program/capture.jpg", size: 1024, modified: time.Unix(1700000000, 0), info: &indexedFileInfo{name: "capture.jpg", mode: 0644, size: 1024, modified: time.Unix(1700000000, 0), device: 1, inode: 1}}
	sample.presentation = basePresentation(sample)
	payload, err := encodeSQLiteEntry(sample)
	if err != nil {
		t.Fatal(err)
	}
	for first := 1; first <= 10000000; first += 100000 {
		_, err := store.db.Exec(`WITH RECURSIVE seq(n) AS(VALUES(?) UNION ALL SELECT n+1 FROM seq WHERE n<?) INSERT INTO entries(id,path,size,modified,nanos,name_key,directory,payload) SELECT n,printf('/Users/fixture/Program/capture-%09d.jpg',n),1024,1700000000,0,printf('capture-%09d.jpg',n),0,? FROM seq`, first, first+99999, payload)
		if err != nil {
			t.Fatal(err)
		}
		if first%1000000 == 1 {
			t.Logf("inserted %d rows", first+99999)
		}
	}
	store.count, store.bytes = 10000000, 1024*10000000
	ids, err := store.orderedIDs(context.Background(), sizeDescending, listSearch{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := model{rows: store, rowOrder: newRowOrder(ids), selected: map[string]bool{}, width: 120, height: 35, opts: options{icons: "emoji"}, totalBytes: store.bytes, maxMarkWidth: 4, markMode: "emoji"}
	var elapsed []time.Duration
	for index := 0; index < 100; index++ {
		begin := time.Now()
		m.moveCursor(7919)
		file, exists := m.focusedFile()
		if !exists {
			t.Fatal("missing row")
		}
		m.applyTrashResult(trashResult{removed: []string{file.path}})
		_ = m.View()
		elapsed = append(elapsed, time.Since(begin))
	}
	sort.Slice(elapsed, func(i, j int) bool { return elapsed[i] < elapsed[j] })
	var typing []time.Duration
	m.opts.paged = true
	m.searching = true
	for i := 0; i < 100; i++ {
		begin := time.Now()
		next, _ := m.Update(runes("x"))
		m = next.(model)
		_ = m.View()
		typing = append(typing, time.Since(begin))
	}
	sort.Slice(typing, func(i, j int) bool { return typing[i] < typing[j] })

	var memory runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&memory)
	info, _ := os.Stat(store.path)
	result := map[string]any{"rows": 10000000, "remaining": m.visibleCount(), "navigation_delete_render_p50_ms": float64(elapsed[50]) / float64(time.Millisecond), "navigation_delete_render_p95_ms": float64(elapsed[94]) / float64(time.Millisecond), "go_live_mib": float64(memory.HeapAlloc) / (1 << 20), "database_gib": float64(info.Size()) / (1 << 30), "cache_rows": store.lru.Len(), "elapsed_s": time.Since(started).Seconds(), "typing_render_p50_ms": float64(typing[50]) / float64(time.Millisecond), "typing_render_p95_ms": float64(typing[94]) / float64(time.Millisecond), "payload_bytes": len(payload)}
	data, _ := json.Marshal(result)
	t.Log(string(data))
	runtime.KeepAlive(m)
}
