package app

import (
	"io/fs"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Synthetic stat data uses a fixed clock and does not read fixture paths.
type searchTestInfo struct {
	mode     fs.FileMode
	modified time.Time
	stat     any
}

func (info searchTestInfo) Name() string       { return "snapshot" }
func (info searchTestInfo) Size() int64        { return 0 }
func (info searchTestInfo) Mode() fs.FileMode  { return info.mode }
func (info searchTestInfo) ModTime() time.Time { return info.modified }
func (info searchTestInfo) IsDir() bool        { return info.mode.IsDir() }
func (info searchTestInfo) Sys() any           { return info.stat }

func TestListSearchSizePredicates(t *testing.T) {
	for _, test := range []struct {
		query string
		size  int64
		want  bool
	}{
		{"size:0", 0, true},
		{"size:1", 1, true},
		{"size:1", 512, true},
		{"size:1", 513, false},
		{"size:+1", 513, true},
		{"size:-1", 0, true},
		{"size:-1", 1, false},
		{"size:1b", 511, true},
		{"size:1c", 1, true},
		{"size:1B", 1, true},
		{"size:1k", 1024, true},
		{"size:1K", 1023, false},
		{"size:-1k", 1023, true},
		{"size:+1k", 1024, false},
		{"size:+1k", 1025, true},
		{"size:1M", 1 << 20, true},
		{"size:+1G", 1 << 30, false},
		{"size:+1G", (1 << 30) + 1, true},
		{"size:-1G", (1 << 30) - 1, true},
		{"size:1g", 1 << 30, true},
		{"size:1T", 1 << 40, true},
		{"size:1P", 1 << 50, true},
		{"SIZE:+1G", (1 << 30) + 1, true},
		{"size:+1", math.MaxInt64, true},
		{"size:9223372036854775807c", math.MaxInt64, true},
		{"size:-1G", -1, false},
	} {
		query, err := parseListSearch(test.query)
		if err != nil {
			t.Fatalf("compile %q: %v", test.query, err)
		}
		if got := query.matches(fileEntry{path: "/size:+1G/snapshot", size: test.size}); got != test.want {
			t.Errorf("%s with %d bytes = %v, want %v", test.query, test.size, got, test.want)
		}
	}
}

func TestListSearchModificationTimePredicates(t *testing.T) {
	now := time.Unix(1800000000, 0)
	const day = 24 * time.Hour
	for _, test := range []struct {
		query string
		age   time.Duration
		want  bool
	}{
		{"mtime:0", 12 * time.Hour, true},
		{"mtime:0", day, false},
		{"mtime:1", day, true},
		{"mtime:1", 2*day - time.Second, true},
		{"mtime:1", 2 * day, false},
		{"mtime:+7", 7*day + time.Second, false},
		{"mtime:+7", 8 * day, true},
		{"mtime:-7", 7*day - time.Second, true},
		{"mtime:-7", 7 * day, false},
		{"mtime:+7d", 7*day + time.Second, true},
		{"mtime:+7d", 7 * day, false},
		{"mtime:-7d", 7*day - time.Second, true},
		{"mtime:-1h30m", 89 * time.Minute, true},
		{"mtime:-1h30m", 90 * time.Minute, false},
		{"mtime:1h30m", 90 * time.Minute, true},
		{"mtime:1w2d3h4m5s", 9*day + 3*time.Hour + 4*time.Minute + 5*time.Second, true},
		{"mtime:0s", 0, true},
		{"mtime:+0s", time.Second, true},
		{"mtime:-0s", -time.Second, true},
		{"mmin:0", 0, true},
		{"mmin:1", time.Second, true},
		{"mmin:1", time.Minute, true},
		{"mmin:1", time.Minute + time.Second, false},
		{"mmin:+1", time.Minute, false},
		{"mmin:+1", time.Minute + time.Second, true},
		{"mmin:-1", time.Minute, true},
		{"mmin:-1", time.Minute + time.Second, false},
		{"mmin:-30", 30 * time.Minute, true},
		{"mmin:-30", 30*time.Minute + time.Second, false},
		{"mmin:+30", 30*time.Minute + time.Second, true},
		{"mmin:30", 29*time.Minute + time.Second, true},
	} {
		query, err := parseListSearch(test.query)
		if err != nil {
			t.Fatalf("compile %q: %v", test.query, err)
		}
		entry := fileEntry{path: "/snapshot", modified: now.Add(-test.age)}
		if got := query.matchesAt(entry, now); got != test.want {
			t.Errorf("%s with age %v = %v, want %v", test.query, test.age, got, test.want)
		}
	}
	query, err := parseListSearch("mtime:-1h")
	if err != nil {
		t.Fatal(err)
	}
	entry := fileEntry{modified: now}
	if !query.matchesAt(entry, now.Add(30*time.Minute)) || query.matchesAt(entry, now.Add(2*time.Hour)) {
		t.Fatal("cached time predicates must use the current filter clock")
	}
}

func TestListSearchMetadataGroupsAndDirectorySemantics(t *testing.T) {
	now := time.Unix(1800000000, 0)
	entry := fileEntry{
		path: "/project/node_modules", size: (1 << 30) + 1,
		modified: now, // Display time may aggregate recent child changes.
		info:     searchTestInfo{mode: fs.ModeDir, modified: now.Add(-10 * 24 * time.Hour)},
	}
	for _, expression := range []string{
		"type:d size:+1G mtime:+7d !backup",
		"type:d (mtime:+7 or size:+2G)",
		"!(type:f or size:-1G)",
	} {
		query, err := parseListSearch(expression)
		if err != nil || !query.matchesAt(entry, now) {
			t.Fatalf("directory must match %q: %v", expression, err)
		}
	}
	for _, expression := range []string{"type:f", "type:d mtime:-1d", "size:-1G"} {
		query, err := parseListSearch(expression)
		if err != nil || query.matchesAt(entry, now) {
			t.Fatalf("directory must not match %q: %v", expression, err)
		}
	}
	query, err := parseListSearch("type:f size:+1c")
	if err != nil || !query.matches(fileEntry{path: "/file", size: 2}) {
		t.Fatal("file type must combine with other metadata")
	}
}

func TestListSearchInvalidMetadataConditions(t *testing.T) {
	for _, expression := range []string{
		"size:", "size:+", "size:-", "size:++1G", "size:--1G", "size:1.5G", "size:1GB", "size:1Z",
		"size:9223372036854775808c", "size:9223372036854775807G",
		"mtime:", "mtime:abc", "mtime:1.5", "mtime:1.5h", "mtime:1hour", "mtime:1H", "mtime:+1h-30m",
		"mtime:1h30", "mtime:9223372036854775807w", "mtime:9223372036854775807s1s",
		"mmin:1h", "mmin:9223372036854775807", "type:", "type:unknown",
		"type:file", "type:dir", "type:directory", "type:l", "type:F", "type:D",
	} {
		_, err := parseListSearch(expression)
		if err == nil || !strings.Contains(err.Error(), "字符") {
			t.Errorf("expected positioned error for %q: %v", expression, err)
		}
	}
	for _, expression := range []string{"\"size:+1G\"", "size\\:+1G"} {
		query, err := parseListSearch(expression)
		if err != nil || !query.matches(fileEntry{path: "/literal/size:+1G"}) {
			t.Errorf("quoted or escaped prefix must remain literal: %q: %v", expression, err)
		}
	}
	for _, expression := range []string{"https://", "unknown:value"} {
		query, err := parseListSearch(expression)
		if err != nil || !query.matches(fileEntry{path: "/literal/" + expression}) {
			t.Errorf("unknown prefix must remain literal: %q: %v", expression, err)
		}
	}
}

func TestPendingDirectorySizeDoesNotMatchSizePredicates(t *testing.T) {
	entry := fileEntry{path: "/pending", size: -1, info: searchTestInfo{mode: fs.ModeDir}}
	for _, expression := range []string{"size:+1c", "!size:+1c", "type:d size:-1G"} {
		query, err := parseListSearch(expression)
		if err != nil || query.matches(entry) {
			t.Fatalf("pending sizes must wait for measurement before matching %q: %v", expression, err)
		}
	}
}

func TestListSearchMetadataUsesScanSnapshot(t *testing.T) {
	if !supportsSearchTime('a') {
		t.Skip("access times unavailable on this platform")
	}
	file := writeFixture(t, t.TempDir(), "snapshot.txt", "data")
	now := time.Now()
	if err := os.Chtimes(file.path, now.Add(-8*24*time.Hour), now.Add(-2*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file.path)
	if err != nil {
		t.Fatal(err)
	}
	file.info, file.modified = info, info.ModTime()
	if err := os.Remove(file.path); err != nil {
		t.Fatal(err)
	}
	query, err := parseListSearch("atime:+7d mtime:+1d size:4c")
	if err != nil || !query.matchesAt(file, now) {
		t.Fatalf("metadata filtering must not stat removed paths: %v", err)
	}
}

func TestListSearchMetadataLiveEditing(t *testing.T) {
	m := fixtureModel(t)
	m = press(m, runes("/size:+2c"))
	if m.searchError != nil || len(m.visible) != 1 || m.files[m.visible[0]].name != "large.mp4" {
		t.Fatal("size must filter actual scanned entries during editing")
	}
	m = press(m, runes(" or mtime:"))
	m = press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.searchError == nil || !m.searching || len(m.visible) != 1 {
		t.Fatal("incomplete metadata must preserve results and prevent submission")
	}
	m = press(m, runes("-1h"))
	if m.searchError != nil || len(m.visible) != 3 {
		t.Fatal("completing metadata must apply it within the expression")
	}
}
