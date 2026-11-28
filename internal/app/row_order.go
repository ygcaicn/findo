package app

import "math/bits"

// Stable row IDs plus an active bitmap. A Fenwick tree indexes 1024-row blocks
// so navigation/rank/deletion touch a bounded number of machine words instead
// of shifting or renumbering the remainder of a multi-million-row view.
type rowOrder struct {
	ids       []uint32
	active    []uint64
	tree      []uint32
	positions []uint32
	sparse    map[uint32]uint32
	pages     map[uint32][]uint32
	count     int
}

func newRowOrder(ids []uint32) *rowOrder {
	order := &rowOrder{ids: ids, active: make([]uint64, (len(ids)+63)/64), tree: make([]uint32, (len(ids)+1023)/1024+1), count: len(ids)}
	var maximum uint32
	for _, id := range ids {
		if id > maximum {
			maximum = id
		}
	}
	if uint64(maximum) > uint64(len(ids))*4+1024 {
		order.sparse = make(map[uint32]uint32, len(ids))
	} else {
		order.positions = make([]uint32, uint64(maximum)+1)
	}
	for index, id := range ids {
		if order.sparse != nil {
			order.sparse[id] = uint32(index + 1)
		} else {
			order.positions[id] = uint32(index + 1)
		}
	}
	for index := range order.active {
		order.active[index] = ^uint64(0)
	}
	if len(ids)%64 != 0 {
		order.active[len(order.active)-1] = (uint64(1) << uint(len(ids)%64)) - 1
	}
	for block := 1; block < len(order.tree); block++ {
		order.tree[block] += uint32(min(1024, len(ids)-(block-1)*1024))
		parent := block + (block & -block)
		if parent < len(order.tree) {
			order.tree[parent] += order.tree[block]
		}
	}
	return order
}

func (order *rowOrder) at(rank int) (uint32, bool) {
	if order == nil || rank < 0 || rank >= order.count {
		return 0, false
	}
	k := uint32(rank + 1)
	block := 0
	for step := 1 << (bits.Len(uint(len(order.tree))) - 1); step > 0; step >>= 1 {
		next := block + step
		if next < len(order.tree) && order.tree[next] < k {
			k -= order.tree[next]
			block = next
		}
	}
	start := block * 16
	for wordIndex := start; wordIndex < min(start+16, len(order.active)); wordIndex++ {
		word := order.active[wordIndex]
		count := uint32(bits.OnesCount64(word))
		if k > count {
			k -= count
			continue
		}
		for k > 1 {
			word &= word - 1
			k--
		}
		slot := wordIndex*64 + bits.TrailingZeros64(word)
		return order.ids[slot], true
	}
	return 0, false
}

func (order *rowOrder) slot(id uint32) (int, bool) {
	var value uint32
	if order.pages != nil {
		if page := order.pages[id/4096]; page != nil {
			value = page[id%4096]
		}
	} else if order.sparse != nil {
		value = order.sparse[id]
	} else if uint64(id) < uint64(len(order.positions)) {
		value = order.positions[id]
	}
	if value == 0 {
		return 0, false
	}
	slot := int(value - 1)
	return slot, order.active[slot/64]&(uint64(1)<<uint(slot%64)) != 0
}
func (order *rowOrder) rank(id uint32) (int, bool) {
	slot, exists := order.slot(id)
	if !exists {
		return 0, false
	}
	block := slot / 1024
	rank := uint32(0)
	for index := block; index > 0; index -= index & -index {
		rank += order.tree[index]
	}
	for word := block * 16; word < slot/64; word++ {
		rank += uint32(bits.OnesCount64(order.active[word]))
	}
	mask := (uint64(1) << uint(slot%64)) - 1
	rank += uint32(bits.OnesCount64(order.active[slot/64] & mask))
	return int(rank), true
}
func (order *rowOrder) remove(id uint32) (int, bool) {
	rank, exists := order.rank(id)
	if !exists {
		return 0, false
	}
	slot, _ := order.slot(id)
	order.active[slot/64] &^= uint64(1) << uint(slot%64)
	for index := slot/1024 + 1; index < len(order.tree); index += index & -index {
		order.tree[index]--
	}
	order.count--
	return rank, true
}

func (order *rowOrder) restore(id uint32) bool {
	var value uint32
	if order.pages != nil {
		if page := order.pages[id/4096]; page != nil {
			value = page[id%4096]
		}
	} else if order.sparse != nil {
		value = order.sparse[id]
	} else if uint64(id) < uint64(len(order.positions)) {
		value = order.positions[id]
	}
	if value == 0 {
		return false
	}
	slot := int(value - 1)
	mask := uint64(1) << uint(slot%64)
	if order.active[slot/64]&mask != 0 {
		return true
	}
	order.active[slot/64] |= mask
	for index := slot/1024 + 1; index < len(order.tree); index += index & -index {
		order.tree[index]++
	}
	order.count++
	return true
}

// Append a transferred batch. Only compact IDs and affected bitmap words move;
// metadata stays in SQLite. Position pages are allocated on demand (16 KiB).
func (order *rowOrder) appendIDs(ids []uint32) {
	if len(ids) == 0 {
		return
	}
	if order.pages == nil {
		order.pages = map[uint32][]uint32{}
	}
	start := len(order.ids)
	order.ids = append(order.ids, ids...)
	needed := (len(order.ids) + 63) / 64
	if needed > len(order.active) {
		order.active = append(order.active, make([]uint64, needed-len(order.active))...)
	}
	for offset, id := range ids {
		slot := start + offset
		page := order.pages[id/4096]
		if page == nil {
			page = make([]uint32, 4096)
			order.pages[id/4096] = page
		}
		page[id%4096] = uint32(slot + 1)
		order.active[slot/64] |= uint64(1) << uint(slot%64)
	}
	order.count += len(ids)
	blocks := (len(order.ids) + 1023) / 1024
	if blocks+1 > len(order.tree) {
		order.tree = append(order.tree, make([]uint32, blocks+1-len(order.tree))...)
	}
	// Existing block totals survive; initialize newly appended Fenwick nodes
	// from prefix sums, then add the transferred rows to their ancestors.
	oldBlocks := (start + 1023) / 1024
	for block := oldBlocks + 1; block <= blocks; block++ {
		lower := block - (block & -block)
		var total uint32
		for i := block - 1; i > lower; i -= i & -i {
			total += order.tree[i]
		}
		order.tree[block] = total
	}
	for slot := start; slot < len(order.ids); {
		block := slot/1024 + 1
		end := min(len(order.ids), block*1024)
		amount := uint32(end - slot)
		for i := block; i < len(order.tree); i += i & -i {
			order.tree[i] += amount
		}
		slot = end
	}
}
