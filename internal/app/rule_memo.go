package app

// Built-in catalogs fit in one machine word. Keep the common path inline and
// allocation-light; larger user catalogs retain a general fallback.
type ruleMemo struct {
	known   uint64
	matched uint64
	extra   map[string]bool
}

func (memo *ruleMemo) get(index int, name string) (bool, bool) {
	if index < 64 {
		bit := uint64(1) << uint(index)
		return memo.matched&bit != 0, memo.known&bit != 0
	}
	value, ok := memo.extra[name]
	return value, ok
}
func (memo *ruleMemo) set(index int, name string, value bool) {
	if index < 64 {
		bit := uint64(1) << uint(index)
		memo.known |= bit
		if value {
			memo.matched |= bit
		} else {
			memo.matched &^= bit
		}
		return
	}
	if memo.extra == nil {
		memo.extra = map[string]bool{}
	}
	memo.extra[name] = value
}
