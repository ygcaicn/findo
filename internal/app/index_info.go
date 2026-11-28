package app

import (
	"io/fs"
	"os"
	"strings"
	"time"
)

// Platform-independent file metadata, including the identity used before moves.
type indexedFileInfo struct {
	name          string
	mode          fs.FileMode
	size          int64
	modified      time.Time
	times         searchTimes
	device, inode uint64
}

func compactFileInfo(info fs.FileInfo, name string) fs.FileInfo {
	if _, ok := info.(*indexedFileInfo); ok {
		return info
	}
	if name == "" {
		name = strings.Clone(info.Name())
	}
	device, inode, _ := fileIdentity(info)
	return &indexedFileInfo{name: name, mode: info.Mode(), size: info.Size(), modified: info.ModTime(), times: searchFileTimes(info), device: device, inode: inode}
}

func (info *indexedFileInfo) Name() string       { return info.name }
func (info *indexedFileInfo) Size() int64        { return info.size }
func (info *indexedFileInfo) Mode() fs.FileMode  { return info.mode }
func (info *indexedFileInfo) ModTime() time.Time { return info.modified }
func (info *indexedFileInfo) IsDir() bool        { return info.mode.IsDir() }
func (info *indexedFileInfo) Sys() any           { return nil }

func sameFileInfo(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	if os.SameFile(a, b) {
		return true
	}
	_, cachedA := a.(*indexedFileInfo)
	_, cachedB := b.(*indexedFileInfo)
	if !cachedA && !cachedB {
		return false
	}
	ad, ai, aok := fileIdentity(a)
	bd, bi, bok := fileIdentity(b)
	if !aok || !bok || ad != bd || ai != bi || a.IsDir() != b.IsDir() {
		return false
	}
	ab, bb := searchFileTimes(a).birth, searchFileTimes(b).birth
	return ab.IsZero() || bb.IsZero() || ab.Equal(bb)
}
