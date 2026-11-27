package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"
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
	ID      uint64 `json:"id"`
	Type    string `json:"type"`
	Path    string `json:"path"`
	Mode    string `json:"mode"`
	Delta   int    `json:"delta"`
	Key     string `json:"key"`
	Message string `json:"message"`
	PID     int    `json:"pid"`
	process *previewProcess
}

type previewRequest struct {
	ID   uint64 `json:"id"`
	Type string `json:"type"`
	Path string `json:"path,omitempty"`
	Mode string `json:"mode,omitempty"`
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
	mu      sync.Mutex
	id      uint64
	closed  bool
	current *previewProcess
	command func() (*exec.Cmd, error)
}

func newPreviewController() *previewController {
	return &previewController{command: previewCommand}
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
	request := previewRequest{ID: id, Type: "show", Path: path, Mode: mode}
	if p.current != nil {
		if err := p.current.encoder.Encode(request); err == nil {
			p.current.lastID.Store(id)
			result.process = p.current
			return result
		}
		p.stopLocked()
	}
	command, err := p.command()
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
		result.err = fmt.Errorf("无法更新原生预览：%w", err)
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
		event.process = process
		if event.Type == "closed" {
			p.mu.Lock()
			if p.current == process {
				p.current = nil
			}
			p.mu.Unlock()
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
	p.closed = true
	p.id++
	p.stopLocked()
}
