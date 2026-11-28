package app

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type rowOperation struct {
	store            *sqliteList
	selection        *rowSelection
	focused          *fileEntry
	paths            []string
	kind             moveKind
	destination      string
	started          time.Time
	journal, restore *undoJournal
	messages         chan rowOperationMsg
}
type rowOperationMsg struct {
	operation *rowOperation
	trash     *trashResult
	collect   *collectResult
	restored  *restoreResult
	done      bool
	err       error
}

func waitRowOperation(op *rowOperation) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-op.messages
		if !ok {
			return nil
		}
		return msg
	}
}
func (op *rowOperation) command() tea.Cmd {
	return tea.Batch(func() tea.Msg {
		defer close(op.messages)
		var operationErr error
		send := func(msg rowOperationMsg) { msg.operation = op; op.messages <- msg }
		if op.restore != nil {
			readErr := op.restore.batches(func(items []movedFile) {
				result := restoreFiles(items)
				var retry []movedFile
				for _, failure := range result.failures {
					retry = append(retry, failure.item)
				}
				if err := op.journal.append(retry); err != nil {
					operationErr = err
				}
				send(rowOperationMsg{restored: &result})
			})
			if readErr != nil {
				operationErr = readErr
			}
			op.restore.close()
		} else {
			batch := make([]fileEntry, 0, 32)
			flush := func() {
				if len(batch) == 0 {
					return
				}
				if op.kind == collectMove {
					result := collectFiles(batch, op.destination, op.started)
					if result.destination != "" {
						op.destination = result.destination
					}
					if err := op.journal.append(result.items); err != nil {
						operationErr = err
					}
					send(rowOperationMsg{collect: &result})
				} else {
					result := moveToTrash(batch)
					if err := op.journal.append(result.items); err != nil {
						operationErr = err
					}
					send(rowOperationMsg{trash: &result})
				}
				batch = make([]fileEntry, 0, 32)
			}
			consume := func(file fileEntry) {
				batch = append(batch, file)
				if len(batch) == 32 {
					flush()
				}
			}
			if op.focused != nil {
				consume(*op.focused)
			} else {
				op.selection.forEach(func(id uint32) bool {
					if file, err := op.store.get(context.Background(), id); err == nil {
						consume(file)
					}
					return true
				})
				for _, path := range op.paths {
					if id, err := op.store.idForPath(context.Background(), path); err == nil {
						if !op.selection.contains(id) {
							if file, err := op.store.get(context.Background(), id); err == nil {
								consume(file)
							}
						}
					}
				}
			}
			flush()
		}
		if err := op.journal.finish(); err != nil {
			operationErr = err
		}
		send(rowOperationMsg{done: true, err: operationErr})
		return nil
	}, waitRowOperation(op), tickCommand())
}
func (m *model) beginRowOperation(kind moveKind, restore *undoJournal) tea.Cmd {
	journal, err := newUndoJournal()
	if err != nil {
		m.status, m.statusErr = err.Error(), true
		return nil
	}
	op := &rowOperation{store: m.rows, selection: m.rowSelection.clone(), kind: kind, destination: m.collectPath, started: m.opts.startedAt, journal: journal, restore: restore, messages: make(chan rowOperationMsg, 1)}
	if restore == nil {
		if m.selectionCount() == 0 {
			if file, ok := m.focusedFile(); ok {
				op.focused = &file
			} else {
				journal.close()
				return nil
			}
		}
		for path := range m.selected {
			op.paths = append(op.paths, path)
		}
	}
	m.activeOperation = op
	m.trashing, m.collecting, m.restoring = restore == nil && kind == trashMove, restore == nil && kind == collectMove, restore != nil
	m.status, m.statusErr = tr("正在处理文件 · 列表可继续移动…"), false
	return m.scheduleFileOperation(op.command())
}
func (m *model) acceptRowOperation(msg rowOperationMsg) tea.Cmd {
	if msg.operation != m.activeOperation {
		return nil
	}
	if msg.done {
		m.activeOperation = nil
		m.trashing, m.collecting, m.restoring = false, false, false
		m.pushUndoJournal(msg.operation.journal)
		if msg.err != nil {
			m.status, m.statusErr = fmt.Sprintf(tr("文件操作记录失败：%v"), msg.err), true
		}
		return tea.Batch(m.saveStartupPreview(), m.startLiveRefresh(), m.startPagedView())
	}
	if msg.trash != nil {
		m.applyTrashResult(*msg.trash)
		m.queueFileChanges(append(append([]string(nil), msg.trash.removed...), msg.trash.missing...))
		if m.opts.index != nil {
			for _, item := range msg.trash.items {
				m.queueFileChanges([]string{item.storedPath})
			}
		}
	}
	if msg.collect != nil {
		m.applyCollectResult(*msg.collect)
		for _, file := range msg.collect.moved {
			m.queueFileChanges([]string{file.source, file.destination})
		}
		m.queueFileChanges(msg.collect.missing)
	}
	if msg.restored != nil {
		m.applyRestoreResult(*msg.restored)
		for _, item := range msg.restored.items {
			m.queueFileChanges([]string{item.path, item.storedPath})
		}
	}
	m.trashing, m.collecting, m.restoring = msg.operation.restore == nil && msg.operation.kind == trashMove, msg.operation.restore == nil && msg.operation.kind == collectMove, msg.operation.restore != nil
	return waitRowOperation(msg.operation)
}
