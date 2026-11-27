package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

const nativePreviewFlag = "--fileclean-preview-host"

var hostBundle struct {
	sync.Once
	executable string
	err        error
}

func previewCommand() (*exec.Cmd, error) {
	if !nativePreviewSupported {
		return nil, fmt.Errorf("此构建未包含原生预览，请使用 CGO_ENABLED=1 go build 或 make build")
	}
	hostBundle.Do(func() { hostBundle.executable, hostBundle.err = preparePreviewHost() })
	if hostBundle.err != nil {
		return nil, hostBundle.err
	}
	return exec.Command(hostBundle.executable, nativePreviewFlag), nil
}

func preparePreviewHost() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	source, err := os.Open(executable)
	if err != nil {
		return "", err
	}
	defer source.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, source); err != nil {
		return "", err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	cache = filepath.Join(cache, "fileclean")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", err
	}
	root := filepath.Join(cache, fmt.Sprintf("preview-%x", hash.Sum(nil)[:16]))
	host := filepath.Join(root, "FilecleanPreview.app", "Contents", "MacOS", "FilecleanPreview")
	if info, err := os.Stat(host); err == nil && info.Mode().IsRegular() && info.Mode()&0o100 != 0 {
		return host, nil
	}
	temporary, err := os.MkdirTemp(cache, ".preview-build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temporary)
	bundle := filepath.Join(temporary, "FilecleanPreview.app")
	contents := filepath.Join(bundle, "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700); err != nil {
		return "", err
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	destination, err := os.OpenFile(filepath.Join(contents, "MacOS", "FilecleanPreview"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(destination, source)
	closeErr := destination.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	info := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.fileclean.preview</string>
<key>CFBundleName</key><string>Fileclean Preview</string>
<key>CFBundleExecutable</key><string>FilecleanPreview</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleVersion</key><string>%s</string>
<key>NSPrincipalClass</key><string>FCPreviewApplication</string>
<key>LSUIElement</key><true/>
<key>NSHighResolutionCapable</key><true/>
</dict></plist>
`, version)
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0o600); err != nil {
		return "", err
	}
	output, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", "--identifier", "com.fileclean.preview", bundle).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("无法准备原生预览宿主：%w", commandError(err, output))
	}
	if err := os.Rename(temporary, root); err != nil {
		// Another instance may have finished preparing the same binary first.
		if _, statErr := os.Stat(host); statErr != nil {
			return "", err
		}
	}
	return host, nil
}
