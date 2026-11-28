package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/klauspost/compress/zstd"
)

const indexPreviewRows = 128

type indexPreview struct {
	Partial     bool     `json:"partial,omitempty"`
	Key         string   `json:"key"`
	Host        string   `json:"host"`
	Query       string   `json:"query,omitempty"`
	Sort        sortMode `json:"sort"`
	Total       int      `json:"total"`
	Visible     int      `json:"visible"`
	Bytes       int64    `json:"bytes"`
	Directories int      `json:"directories"`
	Data        []byte   `json:"zstd"`
}
type indexPreviewRow struct {
	Path     jsonPath  `json:"p"`
	Size     int64     `json:"s"`
	Modified time.Time `json:"m"`
	Payload  []byte    `json:"v"`
}

func previewKey(opts options) string {
	hash := sha256.New()
	collect := ""
	if opts.collectExplicit {
		collect = opts.collectPath
	}
	fmt.Fprintf(hash, "findo-preview-v1|%s|%s|%#v|%#v|%s|%#v", version, opts.query, opts.find, opts.filter, collect, opts.targets)
	for _, path := range opts.configFiles {
		fmt.Fprint(hash, path)
		if data, err := os.ReadFile(path); err == nil {
			hash.Write(data)
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}
func (session *indexSession) startupPreview(opts options) (*indexPreview, []fileEntry) {
	key := previewKey(opts)
	for _, file := range session.files {
		if session.kind == indexQuery && file.meta.QueryKey != file.queryKey {
			continue
		}
		preview := file.meta.Preview
		if source, err := os.Open(file.path + ".view"); err == nil {
			var cached indexPreview
			err = json.NewDecoder(io.LimitReader(source, 256<<10)).Decode(&cached)
			source.Close()
			if err == nil {
				preview = &cached
			}
		}
		if preview == nil || preview.Key != key || preview.Host != session.host || preview.Sort >= sortModeCount {
			continue
		}
		decoder, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(2<<20))
		if err != nil {
			continue
		}
		data, err := decoder.DecodeAll(preview.Data, nil)
		decoder.Close()
		if err != nil || len(data) > 1<<20 {
			continue
		}
		var rows []indexPreviewRow
		if json.Unmarshal(data, &rows) != nil || len(rows) > indexPreviewRows {
			continue
		}
		files := make([]fileEntry, 0, len(rows))
		for _, row := range rows {
			covered := false
			for _, root := range session.roots {
				covered = covered || pathWithinDirectory(string(row.Path), root)
			}
			if !covered {
				files = nil
				break
			}
			entry, err := decodeSQLiteEntry(string(row.Path), row.Size, row.Modified.Unix(), int64(row.Modified.Nanosecond()), row.Payload)
			if err != nil {
				files = nil
				break
			}
			files = append(files, entry)
		}
		if len(files) > 0 || len(rows) == 0 && preview.Visible == 0 {
			return preview, files
		}
	}
	return nil, nil
}

// Capture only stable IDs on the UI thread. Read/encode/compress the bounded
// preview in a command; never serialize the complete list after a local action.
func (m model) saveStartupPreview() tea.Cmd {
	if m.treeEnabled() {
		return nil
	}
	session := m.opts.index
	if session == nil || m.viewWorking || m.viewRequest || m.searchError != nil || m.appliedQuery != m.query || m.appliedSort != m.sort {
		return nil
	}
	if m.scanning && m.rows == nil {
		return nil
	}
	preview := indexPreview{Partial: m.scanning && m.startupCached, Key: previewKey(m.opts), Host: session.host, Query: m.query, Sort: m.sort, Total: m.totalCount(), Visible: m.visibleCount(), Bytes: m.totalBytes, Directories: m.directoryCount}
	store := m.rows
	var ids []uint32
	var files []fileEntry
	if store != nil {
		for rank := 0; rank < min(indexPreviewRows, m.visibleCount()); rank++ {
			id, _ := m.rowOrder.at(rank)
			ids = append(ids, id)
		}
	} else {
		for rank := 0; rank < min(indexPreviewRows, m.visibleCount()); rank++ {
			if file, ok := m.fileAtRank(rank); ok {
				files = append(files, file)
			}
		}
	}
	return func() tea.Msg {
		if store != nil {
			for _, id := range ids {
				if file, err := store.get(context.Background(), id); err == nil {
					files = append(files, file)
				}
			}
		}
		rows := make([]indexPreviewRow, 0, len(files))
		for _, file := range files {
			data, err := encodeSQLiteEntry(file)
			if err != nil {
				return nil
			}
			rows = append(rows, indexPreviewRow{jsonPath(file.path), file.size, file.modified, data})
		}
		data, err := json.Marshal(rows)
		if err != nil || len(data) > 1<<20 {
			return nil
		}
		encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithWindowSize(64<<10))
		if err != nil {
			return nil
		}
		preview.Data = encoder.EncodeAll(data, nil)
		encoder.Close()
		session.previewMu.Lock()
		defer session.previewMu.Unlock()
		for _, file := range session.files {
			session.mu.Lock()
			file.meta.Preview = &preview
			session.mu.Unlock()
			encoded, err := json.Marshal(preview)
			if err != nil || len(encoded) > 256<<10 {
				continue
			}
			tmp, err := os.CreateTemp(filepath.Dir(file.path), "."+filepath.Base(file.path)+".tmp-view-")
			if err != nil {
				continue
			}
			_, err = tmp.Write(encoded)
			closeErr := tmp.Close()
			if err == nil && closeErr == nil {
				err = os.Rename(tmp.Name(), file.path+".view")
			}
			os.Remove(tmp.Name())
		}
		return nil
	}
}
