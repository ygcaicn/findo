package app

// Avoid repeatedly growing and copying a large slice of pointer-rich entries.
// Small fixed blocks are flattened once to an exactly sized result, and are
// released rather than pooled so an idle process does not retain a high peak.
type entryBuilder struct {
	blocks [][]fileEntry
	count  int
}

func (builder *entryBuilder) append(file fileEntry) {
	last := len(builder.blocks) - 1
	if last < 0 || len(builder.blocks[last]) == cap(builder.blocks[last]) {
		capacity := 256
		if last < 0 {
			capacity = 64
		}
		builder.blocks = append(builder.blocks, make([]fileEntry, 0, capacity))
		last++
	}
	builder.blocks[last] = append(builder.blocks[last], file)
	builder.count++
}

func (builder *entryBuilder) finish() []fileEntry {
	if builder.count == 0 {
		return nil
	}
	if len(builder.blocks) == 1 {
		files := builder.blocks[0]
		builder.blocks, builder.count = nil, 0
		return files
	}
	files := make([]fileEntry, builder.count)
	position := 0
	for _, block := range builder.blocks {
		position += copy(files[position:], block)
	}
	builder.blocks, builder.count = nil, 0
	return files
}
