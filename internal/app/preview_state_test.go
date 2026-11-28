package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPreviewFramePersistsAcrossControllersAndFlushesOnClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "preview-window.json")
	p := helperPreviewController(t)
	p.framePath = path
	started := p.apply(p.request(), "move-and-resize")
	if started.err != nil || started.process == nil {
		t.Fatalf("start: %+v", started)
	}
	frame := waitPreviewReady(t, started.process, started.id).Frame
	p.Close()
	if exit := waitPreview(t, started.process); exit.err != nil {
		t.Fatal(exit.err)
	}
	reopened := newPreviewController(path)
	defer reopened.Close()
	if reopened.frame == nil || frame == nil || *reopened.frame != *frame {
		t.Fatalf("saved frame was not restored: %+v -> %+v", frame, reopened.frame)
	}
}

func TestPreviewFrameMissingOrInvalidStateUsesDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preview-window.json")
	if frame := loadPreviewFrame(path); frame != nil {
		t.Fatalf("missing state must use the default: %+v", frame)
	}
	for _, data := range []string{`invalid`, `{"x":10,"y":20,"width":0,"height":500}`} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if frame := loadPreviewFrame(path); frame != nil {
			t.Fatalf("invalid state must use the default: %+v", frame)
		}
	}
}
