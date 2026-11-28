package app

import (
	"context"
	"math/bits"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
)

type rowSelection struct {
	words []uint64
	count int
	bytes int64
	known bool
}

func (selected *rowSelection) contains(id uint32) bool {
	return selected != nil && int(id/64) < len(selected.words) && selected.words[id/64]&(uint64(1)<<uint(id%64)) != 0
}
func (selected *rowSelection) set(id uint32, on bool) {
	if selected.contains(id) == on {
		return
	}
	word := int(id / 64)
	if word >= len(selected.words) {
		selected.words = append(selected.words, make([]uint64, word+1-len(selected.words))...)
	}
	if on {
		selected.words[word] |= uint64(1) << uint(id%64)
		selected.count++
	} else {
		selected.words[word] &^= uint64(1) << uint(id%64)
		selected.count--
	}
}
func (selected *rowSelection) clone() *rowSelection {
	if selected == nil {
		return &rowSelection{known: true}
	}
	copy := *selected
	copy.words = slices.Clone(selected.words)
	return &copy
}

type selectionRequest struct {
	tree         *treeIndex
	treeRefs     []treeRowRef
	ids          []uint32
	active       []uint64
	lower, upper int
	toggle       bool
}
type selectionResult struct {
	err        error
	generation uint64
	selected   *rowSelection
}

func (m model) selectionCount() int {
	if m.rowSelection != nil {
		return m.rowSelection.count + len(m.selected)
	}
	return len(m.selected)
}
func (m *model) requestSelection(lower, upper int, toggle bool) {
	if m.treeEnabled() {
		m.treeSelection(lower, upper, toggle)
		return
	}
	if m.rowOrder == nil || lower < 0 || upper < lower || upper >= m.visibleCount() {
		return
	}
	first, _ := m.rowOrder.at(lower)
	last, _ := m.rowOrder.at(upper)
	start, _ := m.rowOrder.slot(first)
	end, _ := m.rowOrder.slot(last)
	m.selectionGeneration++
	m.selectionRequest = &selectionRequest{ids: m.rowOrder.ids, active: slices.Clone(m.rowOrder.active), lower: start, upper: end, toggle: toggle}
}
func (m *model) startSelection() tea.Cmd {
	request := m.selectionRequest
	if request == nil {
		return nil
	}
	m.selectionRequest = nil
	m.selectionWorking = true
	selected, generation := m.rowSelection.clone(), m.selectionGeneration
	if request.tree != nil {
		return treeSelectionCommand(request, selected, generation)
	}
	return func() tea.Msg {
		all := request.toggle
		if all {
			for slot := request.lower; slot <= request.upper; slot++ {
				if request.active[slot/64]&(uint64(1)<<uint(slot%64)) != 0 && !selected.contains(request.ids[slot]) {
					all = false
					break
				}
			}
		}
		for slot := request.lower; slot <= request.upper; slot++ {
			if request.active[slot/64]&(uint64(1)<<uint(slot%64)) != 0 {
				selected.set(request.ids[slot], !all)
			}
		}
		selected.known = selected.count == 0
		return selectionResult{generation: generation, selected: selected}
	}
}
func (m *model) toggleSQLiteSelection(id uint32, size int64) {
	m.selectionGeneration++
	m.selectionWorking = false
	m.selectionRequest = nil
	if m.rowSelection == nil {
		m.rowSelection = &rowSelection{known: true}
	}
	was := m.rowSelection.contains(id)
	m.rowSelection.set(id, !was)
	if size < 0 {
		m.rowSelection.known = false
	}
	if m.rowSelection.known {
		if was {
			m.rowSelection.bytes -= size
		} else {
			m.rowSelection.bytes += size
		}
	}
}
func transferRowSelection(ctx context.Context, old, next *sqliteList, selected *rowSelection) (*rowSelection, error) {
	result := &rowSelection{known: true}
	if selected.count == 0 {
		return result, nil
	}
	condition := "visible=1"
	if old.revealCovered {
		condition = "matched=1 AND visible>=0"
	}
	rows, err := old.work.QueryContext(ctx, `SELECT id,path,size,modified,nanos,payload FROM entries WHERE `+condition)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint32
		var path string
		var size int64
		var seconds, nanos int64
		var payload []byte
		if err := rows.Scan(&id, &path, &size, &seconds, &nanos, &payload); err != nil {
			return nil, err
		}
		if selected.contains(id) {
			before, err := decodeSQLiteEntry(path, size, seconds, nanos, payload)
			if err != nil {
				return nil, err
			}
			var nextID uint32
			if nextIDValue, err := next.idForPath(ctx, path); err == nil {
				current, err := next.get(ctx, nextIDValue)
				if err != nil || !sameFileInfo(before.info, current.info) {
					continue
				}
				nextID = nextIDValue
				result.set(nextID, true)
				result.bytes += max(current.size, 0)
				result.known = result.known && current.size >= 0
			}
		}
	}
	return result, rows.Err()
}
func (selected *rowSelection) forEach(fn func(uint32) bool) {
	if selected == nil {
		return
	}
	for block, word := range selected.words {
		for word != 0 {
			bit := bits.TrailingZeros64(word)
			if !fn(uint32(block*64 + bit)) {
				return
			}
			word &= word - 1
		}
	}
}
