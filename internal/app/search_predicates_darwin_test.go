package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestListSearchStatTimeFields(t *testing.T) {
	now := time.Unix(1800000000, 0)
	stat := &syscall.Stat_t{
		Atimespec:     syscall.Timespec{Sec: now.Add(-8 * 24 * time.Hour).Unix()},
		Ctimespec:     syscall.Timespec{Sec: now.Add(-2 * time.Hour).Unix()},
		Birthtimespec: syscall.Timespec{Sec: now.Add(-30 * 24 * time.Hour).Unix()},
	}
	entry := fileEntry{info: searchTestInfo{stat: stat, modified: now.Add(-3 * 24 * time.Hour)}}
	for _, expression := range []string{
		"mtime:3 atime:+7d amin:+10000 ctime:0 cmin:120 btime:30 bmin:+40000",
		"(atime:+7d or ctime:+3d) !btime:-20d",
		"Btime:+20d Bmin:+40000",
	} {
		query, err := parseListSearch(expression)
		if err != nil || !query.matchesAt(entry, now) {
			t.Fatalf("stat snapshot must match %q: %v", expression, err)
		}
	}
	for _, expression := range []string{"atime:-1d", "amin:-30", "ctime:+1d", "cmin:-30", "btime:-10d", "bmin:-30"} {
		query, err := parseListSearch(expression)
		if err != nil || query.matchesAt(entry, now) {
			t.Fatalf("stat snapshot must not match %q: %v", expression, err)
		}
		if query.matchesAt(fileEntry{}, now) {
			t.Fatalf("missing stat data must not match %q", expression)
		}
	}
}

func TestListSearchMatchesNativeFindMetadata(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	var files []fileEntry
	for index, size := range []int{0, 1, 511, 512, 513, 1023, 1024, 1025, 2048} {
		file := writeFixture(t, root, "file-"+string(rune('a'+index)), strings.Repeat("x", size))
		age := time.Duration(index)*26*time.Hour + 20*time.Second
		if err := os.Chtimes(file.path, now.Add(-2*age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(file.path)
		if err != nil {
			t.Fatal(err)
		}
		file.info, file.modified = info, info.ModTime()
		files = append(files, file)
	}
	for _, test := range []struct{ prefix, native, value string }{
		{"size", "size", "1"}, {"size", "size", "+1"}, {"size", "size", "-1"},
		{"size", "size", "1k"}, {"size", "size", "+1k"}, {"size", "size", "-1k"},
		{"size", "size", "+512c"}, {"size", "size", "-1M"},
		{"mtime", "mtime", "0"}, {"mtime", "mtime", "1"}, {"mtime", "mtime", "+7"}, {"mtime", "mtime", "-7"},
		{"mtime", "mtime", "+7d"}, {"mtime", "mtime", "-1h30m"},
		{"mmin", "mmin", "1"}, {"mmin", "mmin", "+30"}, {"mmin", "mmin", "-30"},
		{"atime", "atime", "+7"}, {"atime", "atime", "-7d"},
		{"amin", "amin", "1"}, {"amin", "amin", "+30"}, {"amin", "amin", "-30"},
		{"ctime", "ctime", "0"}, {"ctime", "ctime", "+7d"}, {"cmin", "cmin", "-30"},
		{"btime", "Btime", "0"}, {"btime", "Btime", "+7d"}, {"bmin", "Bmin", "-30"},
	} {
		t.Run(test.prefix+":"+test.value, func(t *testing.T) {
			query, err := parseListSearch(test.prefix + ":" + test.value)
			if err != nil {
				t.Fatal(err)
			}
			output, err := exec.Command("/usr/bin/find", root, "-type", "f", "-"+test.native, test.value, "-print0").Output()
			if err != nil {
				t.Fatal(err)
			}
			reference := time.Now()
			var want, got []string
			for _, path := range strings.Split(string(output), "\x00") {
				if path != "" {
					want = append(want, filepath.Base(path))
				}
			}
			for _, file := range files {
				if query.matchesAt(file, reference) {
					got = append(got, file.name)
				}
			}
			sort.Strings(want)
			sort.Strings(got)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("prefix results %v differ from native find %v", got, want)
			}
		})
	}
}
