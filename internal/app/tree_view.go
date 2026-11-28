package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Only compact references to the current level live in memory. Entry payloads
// and group membership stay in SQLite, including for million-entry leaves.
type treeRowRef struct {
	id    uint32
	group bool
}
type treeFrame struct {
	key, title, query string
	cursor, offset    int
	mode              sortMode
}
type treeNavigator struct {
	index          *treeIndex
	key            string
	stack          []treeFrame
	refs           []treeRowRef
	total          int
	bytes          int64
	partial        bool
	states         map[uint32]uint8
	cache          map[int]fileEntry
	query          string
	mode           sortMode
	cursor, offset int
}
type treeViewMsg struct {
	generation uint64
	store      *sqliteList
	navigator  *treeNavigator
	err        error
}

func (index *treeIndex) groupMatches(ctx context.Context, key string, filter listSearch) (bool, error) {
	rows, err := index.store.work.QueryContext(ctx, `SELECT e.path,e.size,e.modified,e.nanos,e.payload FROM tree_members m JOIN entries e ON e.id=m.entry_id WHERE m.key=? AND e.matched=1 AND e.visible>=0`, key)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		var size, seconds, nanos int64
		var payload []byte
		if err := rows.Scan(&path, &size, &seconds, &nanos, &payload); err != nil {
			return false, err
		}
		file, err := decodeSQLiteEntry(path, size, seconds, nanos, payload)
		if err != nil {
			return false, err
		}
		if filter.matches(file) {
			return true, nil
		}
	}
	return false, rows.Err()
}
func (index *treeIndex) selectionState(ctx context.Context, key string, selected *rowSelection) (uint8, error) {
	if selected == nil || selected.count == 0 {
		return 0, nil
	}
	rows, err := index.store.work.QueryContext(ctx, `SELECT e.id FROM tree_members m JOIN entries e ON e.id=m.entry_id WHERE m.key=? AND e.matched=1 AND e.visible>=0`, key)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	yes, no := false, false
	for rows.Next() {
		var id uint32
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		if selected.contains(id) {
			yes = true
		} else {
			no = true
		}
		if yes && no {
			return 1, nil
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if yes {
		return 2, nil
	}
	return 0, nil
}
func (navigator *treeNavigator) load(ctx context.Context, filter listSearch, selected *rowSelection) error {
	index := navigator.index
	for !index.exists(navigator.key) {
		if len(navigator.stack) == 0 {
			navigator.key = ""
			break
		}
		last := navigator.stack[len(navigator.stack)-1]
		navigator.stack = navigator.stack[:len(navigator.stack)-1]
		navigator.key = last.key
	}
	err := index.store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM tree_groups WHERE parent=?)+(SELECT count(*) FROM tree_rows r JOIN entries e ON e.id=r.entry_id WHERE r.parent=? AND e.matched=1 AND e.visible>=0)`, navigator.key, navigator.key).Scan(&navigator.total)
	if err != nil {
		return err
	}
	stats, err := index.groupDetails(ctx, navigator.key)
	navigator.bytes, navigator.partial = stats.Size, stats.Partial
	if err != nil {
		return err
	}
	order := "size DESC,name,path"
	switch navigator.mode {
	case sizeAscending:
		order = "size,name,path"
	case nameAscending:
		order = "name,path"
	case nameDescending:
		order = "name DESC,path"
	case modifiedAscending:
		order = "modified,nanos,name,path"
	case modifiedDescending:
		order = "modified DESC,nanos DESC,name,path"
	}
	// Unfiltered navigation only loads compact ordering columns. Full entry
	// payloads are read for visible rows, or when a filter needs their metadata.
	payload := "NULL"
	if filter.match != nil {
		payload = "e.payload"
	}
	statement := `SELECT kind,id,key,name,size,path,modified,nanos,payload,title,anchor,preview_path,members,partial FROM (
SELECT 1 kind,g.id,g.key,g.name_key name,s.size,g.key path,s.modified,s.nanos,g.display_json payload,g.title,g.anchor,g.preview_path,s.members,s.partial FROM tree_groups g JOIN tree_stats s ON s.key=g.key WHERE g.parent=?
UNION ALL SELECT 0,e.id,'' key,r.name_key name,e.size,e.path,e.modified,e.nanos,` + payload + ` payload,'' title,'' anchor,'' preview_path,0 members,0 partial FROM tree_rows r JOIN entries e ON e.id=r.entry_id WHERE r.parent=? AND e.matched=1 AND e.visible>=0) ORDER BY ` + order

	rows, err := index.store.db.QueryContext(ctx, statement, navigator.key, navigator.key)
	if err != nil {
		return err
	}
	defer rows.Close()
	navigator.refs = nil
	navigator.states = map[uint32]uint8{}
	navigator.cache = map[int]fileEntry{}
	for rows.Next() {
		var kind int
		var id uint32
		var key, name, path string
		var size, seconds, nanos int64
		var payload []byte
		var row treeRow
		if err := rows.Scan(&kind, &id, &key, &name, &size, &path, &seconds, &nanos, &payload, &row.Title, &row.Anchor, &row.PreviewPath, &row.Count, &row.Partial); err != nil {
			return err
		}
		if kind == 1 {
			row.Display = payload
			if filter.match != nil {
				fake := fileEntry{path: row.Title, name: row.Title, size: size}
				if !nameOnlyTreeFilter(filter.node) || !filter.matches(fake) {
					matched, err := index.groupMatches(ctx, key, filter)
					if err != nil {
						return err
					}
					if !matched {
						continue
					}
				}
			}
			state, err := index.selectionState(ctx, key, selected)
			if err != nil {
				return err
			}
			if state != 0 {
				navigator.states[id] = state
			}
			if len(navigator.cache) < 256 {
				row.Key, row.Size = key, size
				if row.Count > 0 {
					row.Modified = time.Unix(seconds, nanos)
				}
				file, err := index.displayEntry(ctx, navigator.key, row)
				if err != nil {
					return err
				}
				file.groupSelection = state
				navigator.cache[len(navigator.refs)] = file
			}
		} else if filter.match != nil {
			file, err := decodeSQLiteEntry(path, size, seconds, nanos, payload)
			if err != nil {
				return err
			}
			if !filter.matches(file) {
				continue
			}
		}
		navigator.refs = append(navigator.refs, treeRowRef{id: id, group: kind == 1})
	}
	return rows.Err()
}
func (navigator *treeNavigator) row(rank int) (fileEntry, bool) {
	if rank < 0 || rank >= len(navigator.refs) {
		return fileEntry{}, false
	}
	if file, ok := navigator.cache[rank]; ok {
		return file, true
	}
	ref := navigator.refs[rank]
	var row treeRow
	if ref.group {
		var seconds, nanos int64
		err := navigator.index.store.db.QueryRow(`SELECT g.key,g.title,g.node,g.anchor,g.preview_path,s.members,s.size,s.partial,s.modified,s.nanos,g.display_json FROM tree_groups g JOIN tree_stats s ON s.key=g.key WHERE g.id=?`, ref.id).Scan(&row.Key, &row.Title, &row.Node, &row.Anchor, &row.PreviewPath, &row.Count, &row.Size, &row.Partial, &seconds, &nanos, &row.Display)
		if err != nil {
			return fileEntry{}, false
		}
		if row.Count > 0 {
			row.Modified = time.Unix(seconds, nanos)
		}
	} else {
		row.ID = ref.id
	}
	file, err := navigator.index.displayEntry(context.Background(), navigator.key, row)
	if err != nil {
		return fileEntry{}, false
	}
	if ref.group {
		file.groupSelection = navigator.states[ref.id]
	}
	if len(navigator.cache) > 256 {
		clear(navigator.cache)
	}
	navigator.cache[rank] = file
	return file, true
}
func (navigator *treeNavigator) title() string {
	var titles []string
	for _, frame := range navigator.stack {
		if frame.title != "" {
			titles = append(titles, frame.title)
		}
	}
	return strings.Join(titles, " / ")
}
func (m model) treeEnabled() bool { return m.opts.plan != nil && m.opts.plan.tree != nil }
func (m *model) enterTree() bool {
	if m.tree == nil {
		return false
	}
	file, ok := m.tree.row(m.cursor)
	if !ok || file.groupKey == "" {
		return false
	}
	next := *m.tree
	next.stack = append(append([]treeFrame(nil), m.tree.stack...), treeFrame{key: m.tree.key, title: file.name, query: m.query, cursor: m.cursor, offset: m.offset, mode: m.sort})
	next.key = file.groupKey
	next.cursor, next.offset = 0, 0
	next.query = ""
	next.mode = m.sort
	m.treeRequest = &next
	m.query = ""
	m.searchCompiledQuery = ""
	m.searchFilter = listSearch{}
	m.viewRequest = true
	return true
}
func (m *model) leaveTree() bool {
	if m.tree == nil || len(m.tree.stack) == 0 {
		return false
	}
	next := *m.tree
	last := next.stack[len(next.stack)-1]
	next.stack = append([]treeFrame(nil), next.stack[:len(next.stack)-1]...)
	next.key, next.cursor, next.offset, next.query, next.mode = last.key, last.cursor, last.offset, last.query, last.mode
	m.treeRequest = &next
	m.query, m.sort = last.query, last.mode
	filter, err := m.parseListFilter()
	if err != nil {
		m.status, m.statusErr = err.Error(), true
		return false
	}
	m.searchCompiledQuery, m.searchFilter = m.query, filter
	m.viewRequest = true
	return true
}
func (m *model) startTreeView() tea.Cmd {
	if m.rows == nil || m.rows.tree == nil || m.fileOperationBusy() || !m.viewRequest || !m.searchDue.IsZero() && time.Now().Before(m.searchDue) {
		return nil
	}
	if m.viewCancel != nil {
		m.viewCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.viewCancel = cancel
	m.viewGeneration++
	generation := m.viewGeneration
	navigator := &treeNavigator{index: m.rows.tree}
	if m.tree != nil {
		*navigator = *m.tree
	}
	if m.treeRequest != nil {
		*navigator = *m.treeRequest
		m.treeRequest = nil
	} else {
		navigator.cursor, navigator.offset = m.cursor, m.offset
	}
	navigator.index = m.rows.tree
	navigator.query, navigator.mode = m.query, m.sort
	m.viewRequest, m.viewWorking = false, true
	filter, selected, store := m.searchFilter, m.rowSelection.clone(), m.rows
	// A canceled or superseded command must not consume this invalidation.
	// Clear it only when the corresponding view is successfully accepted.
	rebuild := m.treeDirty
	return func() tea.Msg {
		if rebuild {
			if err := buildTreeIndex(ctx, store, store.tree.program); err != nil {
				return treeViewMsg{generation, store, navigator, err}
			}
			navigator.index = store.tree
		}
		err := navigator.load(ctx, filter, selected)
		return treeViewMsg{generation, store, navigator, err}
	}
}
func (m *model) acceptTreeView(message treeViewMsg) tea.Cmd {
	if message.generation != m.viewGeneration || message.store != m.rows {
		return nil
	}
	m.viewWorking = false
	if message.err != nil {
		if !errors.Is(message.err, context.Canceled) {
			m.status, m.statusErr = message.err.Error(), true
		}
		return nil
	}
	m.tree = message.navigator
	if !m.fileOperationBusy() {
		m.treeDirty = false
	}
	m.cursor, m.offset = m.tree.cursor, m.tree.offset
	m.cursor = max(0, min(m.cursor, len(m.tree.refs)-1))
	m.keepVisible()
	m.appliedQuery, m.appliedSort = m.tree.query, m.tree.mode
	if file, ok := m.focusedFile(); m.previewOpen && ok && file.groupKey != "" && file.groupPreviewPath == "" {
		return m.requestFocusedPreview(0)
	}
	return m.syncPreview()
}

func (m model) treeView() string {
	frame := m
	frame.tree = nil
	frame.treeRendering = true
	frame.rows = nil
	frame.rowOrder = nil
	frame.startupCached = false
	frame.files = nil
	frame.visible = nil
	frame.pathIndex = map[string]int{}
	frame.selected = map[string]bool{}
	frame.cursor, frame.offset = m.cursor-m.offset, 0
	frame.sqliteStats = &sqliteViewStats{selected: m.selectionCount(), selectedVisible: -1, selectedBytesKnown: m.rowSelection == nil || m.rowSelection.known}
	if m.rowSelection != nil {
		frame.sqliteStats.selectedBytes = m.rowSelection.bytes
	}
	if m.tree == nil {
		frame.opts.browseLocation = tr("正在准备分组列表…")
		frame.sqliteStats.total = 0
		frame.sqliteStats.visible = 0
		return frame.View()
	}
	frame.sqliteStats.total, frame.sqliteStats.visible, frame.sqliteStats.rank = m.tree.total, len(m.tree.refs), m.cursor
	frame.totalBytes, frame.totalBytesPartial = m.tree.bytes, m.tree.partial
	frame.directoryCount = 0
	frame.opts.browseLocation = m.tree.title()
	if frame.opts.browseLocation == "" {
		frame.opts.browseLocation = tr("所有结果")
	}
	for rank := m.offset; rank < min(m.offset+m.pageSize(), len(m.tree.refs)); rank++ {
		file, ok := m.tree.row(rank)
		if !ok {
			continue
		}
		ref := m.tree.refs[rank]
		if ref.group {
			if m.tree.states[ref.id] == 2 {
				frame.selected[file.path] = true
			}
			frame.directoryCount++
		} else if m.rowSelection.contains(ref.id) {
			frame.selected[file.path] = true
		}
		if !ref.group && file.isDirectory() {
			frame.directoryCount++
		}
		frame.pathIndex[file.path] = len(frame.files)
		frame.visible = append(frame.visible, len(frame.files))
		frame.files = append(frame.files, file)
	}
	frame.opts.directories = true
	frame.visibleDirectoryCount = frame.directoryCount
	return frame.View()
}

func nameOnlyTreeFilter(node *searchNode) bool {
	if node == nil {
		return true
	}
	if node.kind == searchTerm {
		switch node.token.mode {
		case "", "match", "imath", "path", "ipath", "name", "iname", "re", "regex":
			return true
		default:
			return false
		}
	}
	for _, child := range node.children {
		if !nameOnlyTreeFilter(child) {
			return false
		}
	}
	return true
}

func (m *model) treeSelection(lower, upper int, toggle bool) {
	if m.tree == nil || lower < 0 || upper >= len(m.tree.refs) || upper < lower {
		return
	}
	refs := append([]treeRowRef(nil), m.tree.refs[lower:upper+1]...)
	m.selectionGeneration++
	m.selectionRequest = &selectionRequest{tree: m.tree.index, treeRefs: refs, toggle: toggle}
}
func treeSelectionCommand(request *selectionRequest, selected *rowSelection, generation uint64) tea.Cmd {
	return func() tea.Msg {
		visit := func(consume func(uint32, int64) bool) error {
			for _, ref := range request.treeRefs {
				if !ref.group {
					file, err := request.tree.store.get(context.Background(), ref.id)
					if err == nil && !consume(ref.id, file.size) {
						return nil
					}
					continue
				}
				var key string
				if err := request.tree.store.db.QueryRow(`SELECT key FROM tree_groups WHERE id=?`, ref.id).Scan(&key); err != nil {
					return err
				}
				stop := false
				err := request.tree.members(context.Background(), key, func(id uint32, size int64) bool {
					if !consume(id, size) {
						stop = true
						return false
					}
					return true
				})
				if err != nil {
					return err
				}
				if stop {
					return nil
				}
			}
			return nil
		}
		all := request.toggle
		if all {
			if err := visit(func(id uint32, _ int64) bool {
				if !selected.contains(id) {
					all = false
					return false
				}
				return true
			}); err != nil {
				return selectionResult{generation: generation, selected: selected, err: err}
			}
		}
		err := visit(func(id uint32, size int64) bool {
			was := selected.contains(id)
			selected.set(id, !all)
			if was != !all && selected.known {
				if size < 0 {
					selected.known = false
				} else if all {
					selected.bytes -= size
				} else {
					selected.bytes += size
				}
			}
			return true
		})
		return selectionResult{generation: generation, selected: selected, err: err}
	}
}

func selectedParentDirectory(store *sqliteList, selected *rowSelection, path string) bool {
	for parent := filepath.Dir(path); ; parent = filepath.Dir(parent) {
		id, err := store.idForPath(context.Background(), parent)
		if err == nil && selected.contains(id) {
			file, err := store.get(context.Background(), id)
			if err == nil && file.isDirectory() {
				return true
			}
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	return false
}
