//go:build darwin || linux

package app

import (
	"io/fs"
	"syscall"
)

func fileIdentity(info fs.FileInfo) (uint64, uint64, bool) {
	if cached, ok := info.(*indexedFileInfo); ok {
		return cached.device, cached.inode, cached.inode != 0
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat == nil {
		return 0, 0, false
	}
	return uint64(stat.Dev), uint64(stat.Ino), true
}
