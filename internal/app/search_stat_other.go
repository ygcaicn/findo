//go:build !darwin && !linux

package app

import "io/fs"

func supportsSearchTime(field byte) bool { return field == 'm' }

func searchFileTimes(info fs.FileInfo) searchTimes {
	if cached, ok := info.(*indexedFileInfo); ok {
		return cached.times
	}
	return searchTimes{}
}
