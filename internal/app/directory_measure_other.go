//go:build !darwin || !cgo

package app

import (
	"context"
	"os"
)

func measureDirectoryNative(ctx context.Context, root string, cached map[string]directorySize, emit func(string, directorySize)) (directorySize, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return directorySize{}, err
	}
	return measureDirectoryPortable(ctx, root, info, cached, emit)
}
