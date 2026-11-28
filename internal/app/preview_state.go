package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

func loadPreviewFrame(path string) *previewFrame {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) && filepath.Base(path) == "preview-window.json" && filepath.Base(filepath.Dir(path)) == "findo" {
		legacy := filepath.Join(filepath.Dir(filepath.Dir(path)), "fileclean", "preview-window.json")
		data, err = os.ReadFile(legacy)
	}
	if err != nil {
		return nil
	}
	var frame previewFrame
	if json.Unmarshal(data, &frame) != nil || !frame.valid() {
		return nil
	}
	return &frame
}

func savePreviewFrame(path string, frame *previewFrame) error {
	if path == "" || !frame.valid() {
		return nil
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, ".preview-window-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (p *previewController) scheduleFrameSaveLocked() {
	if p.framePath == "" {
		return
	}
	if p.frameTimer != nil {
		p.frameTimer.Stop()
	}
	// Coalesce live resize events while preserving the latest frame in memory.
	p.frameTimer = time.AfterFunc(200*time.Millisecond, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if !p.closed {
			_ = savePreviewFrame(p.framePath, p.frame)
		}
	})
}
