package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type previewStarted struct {
	id      uint64
	process *previewProcess
	err     error
}

type previewExited struct {
	id      uint64
	process *previewProcess
	err     error
}

type previewEvent struct {
	ID        uint64        `json:"id"`
	Type      string        `json:"type"`
	Path      string        `json:"path"`
	PathBytes []byte        `json:"path_bytes,omitempty"`
	Mode      string        `json:"mode"`
	Delta     int           `json:"delta"`
	Key       string        `json:"key"`
	Message   string        `json:"message"`
	PID       int           `json:"pid"`
	Frame     *previewFrame `json:"frame,omitempty"`
	process   *previewProcess
}

// AppKit screen coordinates, including the window's title bar. Keep the last
// frame in the parent so a crashing Quick Look host cannot take it with it.
type previewFrame struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (f *previewFrame) valid() bool {
	if f == nil || f.Width <= 0 || f.Height <= 0 {
		return false
	}
	for _, value := range []float64{f.X, f.Y, f.Width, f.Height} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}

type previewRequest struct {
	ID        uint64        `json:"id"`
	Type      string        `json:"type"`
	Path      string        `json:"path,omitempty"`
	PathBytes []byte        `json:"path_bytes,omitempty"`
	Mode      string        `json:"mode,omitempty"`
	Frame     *previewFrame `json:"frame,omitempty"`
}

type previewProcess struct {
	command  *exec.Cmd
	input    io.WriteCloser
	encoder  *json.Encoder
	events   chan previewEvent
	done     chan previewExited
	exited   chan struct{}
	stopping chan struct{}
	lastID   atomic.Uint64
}

// One isolated AppKit application owns the shared QLPreviewPanel. Updating a
// path sends JSON to that host, preserving the same process and native window.
type previewController struct {
	mu          sync.Mutex
	id          uint64
	closed      bool
	current     *previewProcess
	frame       *previewFrame
	framePath   string
	artifactDir string
	frameTimer  *time.Timer
	command     func() (*exec.Cmd, error)
}

func newPreviewController(framePaths ...string) *previewController {
	p := &previewController{command: previewCommand}
	if len(framePaths) > 0 {
		p.framePath = framePaths[0]
		p.frame = loadPreviewFrame(p.framePath)
	}
	return p
}

func (p *previewController) request() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.id++
	return p.id
}

func (p *previewController) apply(id uint64, path string, modes ...string) previewStarted {
	p.mu.Lock()
	defer p.mu.Unlock()
	result := previewStarted{id: id}
	if p.closed || id != p.id {
		return result
	}
	if path == "" {
		p.stopLocked()
		return result
	}
	mode := "quicklook"
	if len(modes) > 0 && modes[0] == "player" {
		mode = "player"
	}
	request := previewRequest{ID: id, Type: "show", Path: path, Mode: mode, Frame: p.frame}
	if !utf8.ValidString(path) {
		request.Path, request.PathBytes = "", []byte(path)
	}
	if p.current != nil {
		if err := p.current.encoder.Encode(request); err == nil {
			p.current.lastID.Store(id)
			result.process = p.current
			return result
		}
		p.stopLocked()
	}
	// Host preparation hashes/copies the binary and may run codesign. Close and
	// newer requests must be able to retire this request while that work runs.
	p.mu.Unlock()
	command, err := p.command()
	p.mu.Lock()
	if p.closed || id != p.id {
		return result
	}
	if err != nil {
		result.err = err
		return result
	}
	input, err := command.StdinPipe()
	if err != nil {
		result.err = err
		return result
	}
	output, err := command.StdoutPipe()
	if err != nil {
		_ = input.Close()
		result.err = err
		return result
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		result.err = err
		return result
	}
	process := &previewProcess{
		command: command, input: input, encoder: json.NewEncoder(input),
		events: make(chan previewEvent, 64), done: make(chan previewExited, 1),
		exited: make(chan struct{}), stopping: make(chan struct{}),
	}
	p.current = process
	result.process = process
	process.lastID.Store(id)
	go p.readProcess(process, output, &stderr)
	if err := process.encoder.Encode(request); err != nil {
		p.stopLocked()
		result.err = fmt.Errorf(tr("无法更新原生预览：%w"), err)
		result.process = nil
	}
	return result
}

func (p *previewController) readProcess(process *previewProcess, output io.Reader, stderr *bytes.Buffer) {
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		var event previewEvent
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			continue
		}
		if len(event.PathBytes) > 0 {
			event.Path = string(event.PathBytes)
		}
		event.process = process
		// Cache geometry as it arrives, before the TUI can process an exit or
		// request a replacement host. Retiring hosts must not overwrite it.
		p.mu.Lock()
		if p.current == process {
			if event.Frame.valid() && (p.frame == nil || *p.frame != *event.Frame) {
				p.frame = event.Frame
				p.scheduleFrameSaveLocked()
			}
			if event.Type == "closed" {
				p.current = nil
			}
		}
		p.mu.Unlock()
		if event.Type == "frame" {
			continue
		}
		if event.Type == "closed" {
			_ = process.input.Close()
		}
		select {
		case process.events <- event:
		case <-process.stopping:
		}
	}
	err := process.command.Wait()
	if err == nil {
		err = scanner.Err()
	}
	p.mu.Lock()
	if p.current == process {
		p.current = nil
	}
	p.mu.Unlock()
	process.done <- previewExited{id: process.lastID.Load(), process: process, err: commandError(err, stderr.Bytes())}
	close(process.exited)
}

func (p *previewController) stopLocked() {
	if p.current == nil {
		return
	}
	process := p.current
	p.current = nil
	close(process.stopping)
	// EOF asks the host to close its panel and stop playback on its main loop.
	_ = process.input.Close()
	go func() {
		select {
		case <-process.exited:
		case <-time.After(2 * time.Second):
			_ = process.command.Process.Kill()
		}
	}()
}

func (p *previewController) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if p.frameTimer != nil {
		p.frameTimer.Stop()
	}
	_ = savePreviewFrame(p.framePath, p.frame)
	p.closed = true
	p.id++
	p.stopLocked()
	if p.artifactDir != "" {
		_ = os.RemoveAll(p.artifactDir)
	}
}
