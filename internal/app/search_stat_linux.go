package app

import (
	"io/fs"
	"syscall"
	"time"
)

func supportsSearchTime(field byte) bool { return field != 'b' }

func searchFileTimes(info fs.FileInfo) searchTimes {
	if cached, ok := info.(*indexedFileInfo); ok {
		return cached.times
	}
	if info == nil {
		return searchTimes{}
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat == nil {
		return searchTimes{}
	}
	return searchTimes{
		access: time.Unix(stat.Atim.Sec, stat.Atim.Nsec),
		change: time.Unix(stat.Ctim.Sec, stat.Ctim.Nsec),
	}
}
