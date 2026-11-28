package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"
)

// An operation may involve millions of rows. Keep undo records on disk and
// restore in bounded batches, while retaining the existing 100-operation limit.
type undoJournal struct {
	path   string
	file   *os.File
	writer *bufio.Writer
	count  int
}
type undoRecord struct {
	Path, Stored    string
	Size            int64
	Kind            moveKind
	EntrySize       int64
	Modified        time.Time
	Entry, Identity []byte
}

func newUndoJournal() (*undoJournal, error) {
	file, err := os.CreateTemp("", "findo-undo-*.jsonl")
	if err != nil {
		return nil, err
	}
	return &undoJournal{path: file.Name(), file: file, writer: bufio.NewWriterSize(file, 32<<10)}, nil
}
func (journal *undoJournal) append(items []movedFile) error {
	for _, item := range items {
		data, err := encodeSQLiteEntry(item.entry)
		if err != nil {
			return err
		}
		identity, err := encodeSQLiteEntry(fileEntry{path: item.storedPath, info: item.info})
		if err != nil {
			return err
		}
		row := undoRecord{item.path, item.storedPath, item.size, item.kind, item.entry.size, item.entry.modified, data, identity}
		if err := json.NewEncoder(journal.writer).Encode(row); err != nil {
			return err
		}
		journal.count++
	}
	return nil
}
func (journal *undoJournal) finish() error {
	if journal == nil || journal.file == nil {
		return nil
	}
	err := journal.writer.Flush()
	err = errors.Join(err, journal.file.Close())
	journal.file = nil
	journal.writer = nil
	return err
}
func (journal *undoJournal) close() {
	if journal != nil {
		journal.finish()
		os.Remove(journal.path)
	}
}
func (journal *undoJournal) batches(consume func([]movedFile)) error {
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
		entry, err := decodeSQLiteEntry(row.Path, row.EntrySize, row.Modified.Unix(), int64(row.Modified.Nanosecond()), row.Entry)
		if err != nil {
			return err
		}
		identity, err := decodeSQLiteEntry(row.Stored, 0, 0, 0, row.Identity)
		if err != nil {
			return err
		}
		batch = append(batch, movedFile{path: row.Path, storedPath: row.Stored, size: row.Size, info: identity.info, entry: entry, kind: row.Kind})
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
		m.undoJournals[i].close()
	}
	m.undoSteps = append([][]movedFile(nil), m.undoSteps[extra:]...)
	if len(m.undoJournals) >= extra {
		m.undoJournals = append([]*undoJournal(nil), m.undoJournals[extra:]...)
	}
}
func (m *model) closeUndoJournals() {
	for _, journal := range m.undoJournals {
		journal.close()
	}
}
