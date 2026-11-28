package app

import (
	tea "github.com/charmbracelet/bubbletea"
	"testing"
)

func TestPreparedLiveRefreshRechecksNewSearchInput(t *testing.T) {
	m := fixtureModel(t)
	m.scanning, m.liveGeneration = true, 1
	result := scanResult{files: append([]fileEntry(nil), m.files...), materialized: true}
	message := m.prepareLiveResult(result, 1, false)
	m = press(m, runes("/tiny"))
	command := m.acceptLiveResult(message)
	if command == nil || !m.scanning || m.query != "tiny" {
		t.Fatal("outdated search snapshot was applied on the UI thread")
	}
	updated := command().(liveScanResult)
	if command := m.acceptLiveResult(updated); command != nil {
		t.Fatal("current search snapshot was rejected")
	}
	if m.scanning || !m.searching || len(m.visible) != 1 || m.files[m.visible[0]].name != "tiny.mp4" || m.query != "tiny" {
		t.Fatal("refresh overwrote input entered while the worker was running")
	}
}

func TestPreparedLiveRefreshPreservesLatestFocusAndSort(t *testing.T) {
	m := fixtureModel(t)
	m.scanning, m.liveGeneration = true, 1
	result := scanResult{files: append([]fileEntry(nil), m.files...), materialized: true}
	message := m.prepareLiveResult(result, 1, false)
	m.setSort(nameDescending)
	m.moveCursor(1)
	focus := m.focusedPath()
	command := m.acceptLiveResult(message)
	if command == nil {
		t.Fatal("stale sort should be recomputed in a command")
	}
	if command := m.acceptLiveResult(command().(liveScanResult)); command != nil {
		t.Fatal("latest sort was rejected")
	}
	if m.sort != nameDescending || m.focusedPath() != focus || m.scanning {
		t.Fatal("worker reset the latest focus or sort")
	}
}

func TestPreparedLiveRefreshDiscardsOlderGeneration(t *testing.T) {
	m := fixtureModel(t)
	m.scanning, m.liveGeneration = true, 2
	if command := m.acceptLiveResult(liveScanResult{generation: 1}); command != nil || !m.scanning || len(m.files) != 3 {
		t.Fatal("an old result affected the active refresh")
	}
}

func TestPreparedLiveRefreshLeavesOldArraysUsableDuringWorker(t *testing.T) {
	m := fixtureModel(t)
	m.scanning, m.liveGeneration = true, 1
	snapshot := m
	result := scanResult{files: append([]fileEntry(nil), m.files...), materialized: true}
	done := make(chan liveScanResult, 1)
	go func() { done <- snapshot.prepareLiveResult(result, 1, false) }()
	for count := 0; count < 100; count++ {
		m = press(m, tea.KeyMsg{Type: tea.KeyDown})
		m = press(m, tea.KeyMsg{Type: tea.KeyUp})
		_ = m.View()
	}
	if command := m.acceptLiveResult(<-done); command != nil {
		t.Fatal("unchanged view should transfer immediately")
	}
}
