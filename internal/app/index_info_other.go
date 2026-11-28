//go:build !darwin && !linux

package app

import "io/fs"

func fileIdentity(info fs.FileInfo) (uint64, uint64, bool) {
	if cached, ok := info.(*indexedFileInfo); ok {
		return cached.device, cached.inode, cached.inode != 0
	}
	return 0, 0, false
}
