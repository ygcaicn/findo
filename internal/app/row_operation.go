package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type rowOperation struct {
	treeMode         bool
	treeGroup        string
	hooks            *ruleHookEngine
	store            *sqliteList
	selection        *rowSelection
	focused          *fileEntry
	paths            []string
	kind             moveKind
	destination      string
	started          time.Time
	journal, restore *undoJournal
	unrecorded       []movedFile
	retainRestore    bool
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
		if op.treeMode && op.restore == nil && op.treeGroup != "" {
			operationErr = op.store.tree.members(context.Background(), op.treeGroup, func(id uint32, _ int64) bool { op.selection.set(id, true); return true })
		}
		if op.restore != nil {
			var blocked []string
			readErr := op.restore.batches(func(items []movedFile) {
				var ready []movedFile
				var result restoreResult
				for _, item := range items {
					var err error
					for _, path := range blocked {
						if pathWithinDirectory(item.path, path) {
							err = fmt.Errorf("parent restore failed: %s", path)
							break
						}
					}
					if err != nil {
						result.failures = append(result.failures, restoreFailure{item, err})
					} else {
						ready = append(ready, item)
					}
				}
				batch := restoreFiles(ready)
				result.items, result.restored = batch.items, batch.restored
				result.hooksCompleted, result.completedHooks = batch.hooksCompleted, batch.completedHooks
				result.failures = append(result.failures, batch.failures...)
				var retry []movedFile
				for _, failure := range result.failures {
					retry = append(retry, failure.item)
					if !failure.item.hookPending && failure.item.info != nil && failure.item.info.IsDir() {
						blocked = append(blocked, filepath.Clean(failure.item.path))
					}
				}
				if err := op.journal.append(retry); err != nil {
					operationErr = errors.Join(operationErr, err)
				}
				send(rowOperationMsg{restored: &result})
			})
			if readErr != nil {
				operationErr = readErr
			}
			// Keep the source journal until every retry record is durable.
			if err := op.journal.finish(); err != nil {
				operationErr = errors.Join(operationErr, err)
			}
			if readErr == nil && operationErr == nil {
				op.restore.closeCompletedHookStorage()
			} else {
				op.retainRestore = true
			}
		} else {
			batch := make([]fileEntry, 0, 32)
			flush := func() {
				if len(batch) == 0 || operationErr != nil {
					return
				}
				if op.kind == collectMove {
					result := collectFiles(batch, op.destination, op.started)
					if result.destination != "" {
						op.destination = result.destination
					}
					if err := op.journal.append(result.items); err != nil {
						operationErr = err
						op.unrecorded = append(op.unrecorded, result.items...)
					}
					send(rowOperationMsg{collect: &result})
				} else {
					result := moveToTrashWithHooks(batch, op.hooks)
					if err := op.journal.append(result.items); err != nil {
						operationErr = err
						op.unrecorded = append(op.unrecorded, result.items...)
					}
					send(rowOperationMsg{trash: &result})
				}
				batch = make([]fileEntry, 0, 32)
			}
			consume := func(file fileEntry) {
				if operationErr != nil {
					return
				}
				if op.treeMode {
					var allowed int
					if err := op.store.db.QueryRow(`SELECT 1 FROM tree_members WHERE key='' AND entry_id=(SELECT id FROM entries WHERE path=?)`, file.path).Scan(&allowed); err != nil {
						return
					}
					if selectedParentDirectory(op.store, op.selection, file.path) {
						return
					}
				}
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
					return operationErr == nil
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
	journal, err := newUndoJournal(m.undoDirectory())
	if err != nil {
		m.status, m.statusErr = err.Error(), true
		return nil
	}
	op := &rowOperation{hooks: m.opts.hooks, store: m.rows, selection: m.rowSelection.clone(), kind: kind, destination: m.collectPath, started: m.opts.startedAt, journal: journal, restore: restore, messages: make(chan rowOperationMsg, 1)}
	op.treeMode = m.treeEnabled()
	if restore == nil {
		if m.selectionCount() == 0 {
			if file, ok := m.focusedFile(); ok {
				if file.groupKey != "" && file.covered == 0 {
					journal.close()
					m.status, m.statusErr = tr("组内没有可操作条目"), false
					return nil
				}
				if file.groupKey != "" {
					op.treeGroup = file.groupKey
				} else {
					op.focused = &file
				}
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
		if msg.operation.retainRestore {
			msg.operation.journal.close()
			m.pushUndoJournal(msg.operation.restore)
		} else {
			m.pushUndoJournal(msg.operation.journal)
		}
		if len(msg.operation.unrecorded) > 0 {
			m.pushUndo(msg.operation.unrecorded)
		}
		if msg.err != nil {
			m.status, m.statusErr = fmt.Sprintf(tr("文件操作记录失败：%v"), msg.err), true
		}
		if m.treeEnabled() {
			m.viewRequest = true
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
