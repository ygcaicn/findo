package app

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// An operation may involve millions of rows. Keep undo records on disk and
// restore in bounded batches, while retaining the existing 100-operation limit.
type undoJournal struct {
	path   string
	file   *os.File
	writer *bufio.Writer
	count  int
	lock   *os.File
}
type undoRecord struct {
	Hooks           []trashHookRecord `json:",omitempty"`
	HookPending     bool              `json:",omitempty"`
	Path, Stored    jsonPath
	Size            int64
	Kind            moveKind
	EntrySize       int64
	Modified        time.Time
	Entry, Identity []byte
}

func newUndoJournal(directories ...string) (*undoJournal, error) {
	directory := ""
	if len(directories) > 0 {
		directory = directories[0]
	}
	if directory == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		directory = filepath.Join(config, "findo", "undo")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(directory, "findo-undo-*.jsonl")
	if err != nil {
		return nil, err
	}
	lock, err := lockIndex(file.Name())
	if err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, err
	}
	parent, err := os.Open(directory)
	if err == nil {
		err = parent.Sync()
		err = errors.Join(err, parent.Close())
	}
	if err != nil {
		file.Close()
		lock.Close()
		os.Remove(file.Name())
		return nil, err
	}
	return &undoJournal{path: file.Name(), file: file, writer: bufio.NewWriterSize(file, 32<<10), lock: lock}, nil
}
func (journal *undoJournal) append(items []movedFile) (result error) {
	if len(items) == 0 {
		return nil
	}
	if journal.file == nil || journal.writer == nil {
		return fmt.Errorf("undo journal is closed")
	}
	offset, err := journal.file.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	count := journal.count
	defer func() {
		if result != nil {
			// Remove a partial batch so earlier durable records remain readable.
			result = errors.Join(result, journal.file.Truncate(offset))
			_, err := journal.file.Seek(offset, io.SeekStart)
			result = errors.Join(result, err)
			journal.writer.Reset(journal.file)
			journal.count = count
		}
	}()
	for _, item := range items {
		data, err := encodeSQLiteEntry(item.entry)
		if err != nil {
			return err
		}
		identity, err := encodeSQLiteEntry(fileEntry{path: item.storedPath, info: item.info})
		if err != nil {
			return err
		}
		row := undoRecord{Path: jsonPath(item.path), Stored: jsonPath(item.storedPath), Size: item.size, Kind: item.kind,
			EntrySize: item.entry.size, Modified: item.entry.modified, Entry: data, Identity: identity, Hooks: item.hooks, HookPending: item.hookPending}
		if err := json.NewEncoder(journal.writer).Encode(row); err != nil {
			return err
		}
		journal.count++
	}
	if err := journal.writer.Flush(); err != nil {
		return err
	}
	return journal.file.Sync()
}
func (journal *undoJournal) finish() error {
	if journal == nil || journal.file == nil {
		return nil
	}
	err := journal.writer.Flush()
	err = errors.Join(err, journal.file.Sync())
	err = errors.Join(err, journal.file.Close())
	journal.file = nil
	journal.writer = nil
	return err
}
func (journal *undoJournal) close() {
	if journal != nil {
		journal.finish()
		os.Remove(journal.path)
		journal.release()
	}
}

func (journal *undoJournal) closeCompletedHookStorage() {
	// Keep a readable handle while unlinking the original journal. A crash
	// before unlink preserves completion markers for a safe hook-only retry.
	file, err := os.Open(journal.path)
	journal.close()
	if err != nil {
		return
	}
	defer file.Close()
	if _, err := os.Lstat(journal.path); !os.IsNotExist(err) {
		return
	}
	decoder := json.NewDecoder(bufio.NewReader(file))
	for {
		var record undoRecord
		if err := decoder.Decode(&record); err != nil {
			return
		}
		discardCompletedHookStorage([]movedFile{{hooks: record.Hooks}})
	}
}
func (journal *undoJournal) batches(consume func([]movedFile)) error {
	// Sort globally by destination depth without materializing millions of rows.
	// Each pass streams one depth, so parents in later journal batches restore first.
	depths := map[int]bool{}
	if err := journal.readBatches(-1, func(items []movedFile) {
		for _, item := range items {
			depths[pathDepth(item.path)] = true
		}
	}); err != nil {
		return err
	}
	var order []int
	for depth := range depths {
		order = append(order, depth)
	}
	slices.Sort(order)
	for _, depth := range order {
		if err := journal.readBatches(depth, consume); err != nil {
			return err
		}
	}
	return nil
}
func (journal *undoJournal) readBatches(depth int, consume func([]movedFile)) error {
	file, err := os.Open(journal.path)
	if err != nil {
		return err
	}
	defer file.Close()
	decoder := json.NewDecoder(bufio.NewReaderSize(file, 32<<10))
	batch := make([]movedFile, 0, 32)
	for {
		var row undoRecord
		err := decoder.Decode(&row)
		if errors.Is(err, io.EOF) {
			if len(batch) > 0 {
				consume(batch)
			}
			return nil
		}
		if err != nil {
			return err
		}
		if depth >= 0 && pathDepth(string(row.Path)) != depth {
			continue
		}
		entry, err := decodeSQLiteEntry(string(row.Path), row.EntrySize, row.Modified.Unix(), int64(row.Modified.Nanosecond()), row.Entry)
		if err != nil {
			return err
		}
		identity, err := decodeSQLiteEntry(string(row.Stored), 0, 0, 0, row.Identity)
		if err != nil {
			return err
		}
		batch = append(batch, movedFile{path: string(row.Path), storedPath: string(row.Stored), size: row.Size, info: identity.info, entry: entry, kind: row.Kind, hooks: row.Hooks, hookPending: row.HookPending})
		if len(batch) == 32 {
			consume(batch)
			batch = make([]movedFile, 0, 32)
		}
	}
}
func (m *model) pushUndoJournal(journal *undoJournal) {
	if journal == nil {
		return
	}
	if journal.count == 0 {
		journal.close()
		return
	}
	for len(m.undoJournals) < len(m.undoSteps) {
		m.undoJournals = append(m.undoJournals, nil)
	}
	m.undoSteps = append(m.undoSteps, nil)
	m.undoJournals = append(m.undoJournals, journal)
	m.trimUndoSteps()
}
func (m *model) trimUndoSteps() {
	if len(m.undoSteps) <= maxUndoSteps {
		return
	}
	extra := len(m.undoSteps) - maxUndoSteps
	for i := 0; i < min(extra, len(m.undoJournals)); i++ {
		if journal := m.undoJournals[i]; journal != nil {
			_ = journal.readBatches(-1, discardHookStorage)
		}
		m.undoJournals[i].close()
	}
	for _, items := range m.undoSteps[:extra] {
		discardHookStorage(items)
	}
	m.undoSteps = append([][]movedFile(nil), m.undoSteps[extra:]...)
	if len(m.undoJournals) >= extra {
		m.undoJournals = append([]*undoJournal(nil), m.undoJournals[extra:]...)
	}
}

func discardHookStorage(items []movedFile) {
	for _, item := range items {
		for _, record := range item.hooks {
			removeHookStorage(record.Storage)
		}
	}
}
func (m *model) closeUndoJournals() {
	for _, journal := range m.undoJournals {
		journal.release()
	}
}

func (journal *undoJournal) release() {
	if journal == nil {
		return
	}
	journal.finish()
	if journal.lock != nil {
		journal.lock.Close()
		journal.lock = nil
	}
}

func (m model) undoDirectory() string {
	if m.opts.previewStatePath == "" {
		return ""
	}
	var roots []string
	for _, target := range m.opts.targets {
		roots = append(roots, target.root)
	}
	slices.Sort(roots)
	key := sha256.Sum256([]byte(strings.Join(roots, "\x00")))
	return filepath.Join(filepath.Dir(m.opts.previewStatePath), "undo", fmt.Sprintf("%x", key[:16]))
}

func (m *model) loadUndoJournals() error {
	if m.undoDirectory() == "" {
		return nil
	}
	paths, err := filepath.Glob(filepath.Join(m.undoDirectory(), "findo-undo-*.jsonl"))
	if err != nil {
		return err
	}
	type saved struct {
		path     string
		modified time.Time
	}
	var records []saved
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && info.Size() > 0 {
			records = append(records, saved{path, info.ModTime()})
		}
	}
	slices.SortFunc(records, func(a, b saved) int { return a.modified.Compare(b.modified) })
	for _, record := range records {
		lock, err := lockIndex(record.path)
		if err != nil {
			continue
		} // Another running instance owns this operation.
		m.pushUndoJournal(&undoJournal{path: record.path, count: 1, lock: lock})
	}
	return nil
}
