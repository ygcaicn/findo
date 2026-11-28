//go:build !darwin && !linux

package app

import (
	"os"
	"path/filepath"
)

func lockIndex(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
}
