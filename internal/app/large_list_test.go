package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func largeListModel(count int) model {
	m := model{width: 120, height: 32, selected: map[string]bool{}, opts: options{icons: "emoji"}}
	for index := 0; index < count; index++ {
		name := fmt.Sprintf("photo-%05d.jpg", index)
		file := fileEntry{name: name, path: "/fixture/wework/account/Caches/" + name, foldedName: strings.ToLower(name), foldedPath: "/fixture/wework/account/caches/" + name, size: 1024}
		file.presentation = basePresentation(file)
		m.files = append(m.files, file)
	}
	m.rebuildVisible("")
	return m
}
func BenchmarkLargePhotoListView(b *testing.B) {
	m := largeListModel(12000)
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		_ = m.View()
	}
}

func BenchmarkPhotoClassification(b *testing.B) {
	presets, err := loadAppPresets(builtinAppPresets)
	if err != nil {
		b.Fatal(err)
	}
	catalog, err := newRuleCatalog(presets)
	if err != nil {
		b.Fatal(err)
	}
	catalog.home = "/fixture"
	annotations, err := newRuleAnnotations(catalog, []scanTarget{{root: "/fixture"}}, nil)
	if err != nil {
		b.Fatal(err)
	}
	classifiers, badges := builtinPresentation()
	engine, err := newPresentationEngine(appConfiguration{Classifiers: classifiers, Badges: badges}, catalog)
	if err != nil {
		b.Fatal(err)
	}
	session := engine.session()
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		file := fileEntry{name: "IMAGE_2026.JPG", path: "/fixture/WeWork/Profile/Caches/IMAGE_2026.JPG", size: 1024}
		annotations.apply(&file, now)
		session.apply(context.Background(), &file, now)
	}
}

// Opt-in, read-only benchmark against a configured query. It never previews,
// moves or opens file contents, and does not create collection directories.
func BenchmarkConfiguredScan(b *testing.B) {
	query := os.Getenv("FINDO_BENCH_QUERY")
	if query == "" {
		b.Skip("set FINDO_BENCH_QUERY for a read-only scan benchmark")
	}
	opts, _, err := parseOptions([]string{"-q", query}, io.Discard)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	var count int
	for index := 0; index < b.N; index++ {
		result := opts.plan.scan(context.Background())
		if result.err != nil {
			b.Fatal(result.err)
		}
		sortFiles(result.files, sizeDescending)
		count = len(result.files)
	}
	b.ReportMetric(float64(count), "items/op")
}

func BenchmarkLargePhotoSearch(b *testing.B) {
	m := largeListModel(12000)
	m.query = "photo-00"
	m.filterVisible("")
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		m.filterVisible("")
	}
}

func BenchmarkLiveRefreshUIApply(b *testing.B) {
	m := largeListModel(100000)
	files := append([]fileEntry(nil), m.files...)
	result := scanResult{files: files, materialized: true}
	view := m.prepareLiveList(files)
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		m.applyLiveList(result, view)
	}
}

func BenchmarkLiveRefreshPreparation(b *testing.B) {
	m := largeListModel(100000)
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		b.StopTimer()
		files := append([]fileEntry(nil), m.files...)
		files[len(files)/2].size++
		b.StartTimer()
		view := m.prepareLiveList(files)
		if len(view.state.files) != len(m.files) {
			b.Fatal("incomplete view")
		}
	}
}

func BenchmarkSingleTrashResult(b *testing.B) {
	for _, count := range []int{100000, 1000000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			b.ReportAllocs()
			for index := 0; index < b.N; index++ {
				b.StopTimer()
				m := largeListModel(count)
				path := m.files[count/2].path
				b.StartTimer()
				m.applyTrashResult(trashResult{removed: []string{path}})
			}
		})
	}
}
