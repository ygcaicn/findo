package app

import (
	"io/fs"
	"syscall"
	"time"
)

func supportsSearchTime(field byte) bool { return true }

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
		access: time.Unix(stat.Atimespec.Sec, stat.Atimespec.Nsec),
		change: time.Unix(stat.Ctimespec.Sec, stat.Ctimespec.Nsec),
		birth:  time.Unix(stat.Birthtimespec.Sec, stat.Birthtimespec.Nsec),
	}
}
