package app

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
)

// Positions are UTF-8 byte offsets at grapheme boundaries, so editing keeps
// Chinese, combining marks and emoji sequences intact.
func previousSearchCharacter(value string, position int) int {
	if position <= 0 {
		return 0
	}
	iterator := uniseg.NewGraphemes(value)
	for iterator.Next() {
		start, end := iterator.Positions()
		if end >= position {
			return start
		}
	}
	return len(value)
}
func nextSearchCharacter(value string, position int) int {
	iterator := uniseg.NewGraphemes(value)
	for iterator.Next() {
		_, end := iterator.Positions()
		if end > position {
			return end
		}
	}
	return len(value)
}
func previousSearchWord(value string, position int) int {
	for position > 0 {
		character, size := utf8.DecodeLastRuneInString(value[:position])
		if !unicode.IsSpace(character) {
			break
		}
		position -= size
	}
	for position > 0 {
		character, size := utf8.DecodeLastRuneInString(value[:position])
		if unicode.IsSpace(character) {
			break
		}
		position -= size
	}
	return position
}
func nextSearchWord(value string, position int) int {
	for position < len(value) {
		character, size := utf8.DecodeRuneInString(value[position:])
		if !unicode.IsSpace(character) {
			break
		}
		position += size
	}
	for position < len(value) {
		character, size := utf8.DecodeRuneInString(value[position:])
		if unicode.IsSpace(character) {
			break
		}
		position += size
	}
	return position
}
func safeSearchInput(value string) string {
	return strings.Map(func(character rune) rune {
		if character == '\u200d' || character == '\u200c' {
			return character
		}
		if unicode.IsControl(character) || unicode.Is(unicode.Cf, character) {
			return '�'
		}
		return character
	}, strings.ToValidUTF8(value, "�"))
}

type searchDebounceMsg struct{ revision uint64 }

func (m *model) rememberQuery() {
	if strings.TrimSpace(m.query) == "" {
		return
	}
	for index, query := range m.queryHistory {
		if query == m.query {
			m.queryHistory = append(m.queryHistory[:index], m.queryHistory[index+1:]...)
			break
		}
	}
	m.queryHistory = append(m.queryHistory, m.query)
	if len(m.queryHistory) > 100 {
		m.queryHistory = m.queryHistory[len(m.queryHistory)-100:]
	}
	m.historyPosition = len(m.queryHistory)
}

func (m model) searchInputView(width int) string {
	prefix := "/ "
	available := max(0, width-ansi.StringWidth(prefix))
	if available == 0 {
		return fit(prefix, width)
	}
	position := max(0, min(m.searchCursor, len(m.query)))
	before, after := m.query[:position], m.query[position:]
	caret, tail := " ", ""
	if after != "" {
		end := nextSearchCharacter(after, 0)
		caret, tail = after[:end], after[end:]
	}
	caretWidth := ansi.StringWidth(caret)
	afterBudget := min(8, max(0, (available-caretWidth)/3))
	beforeBudget := max(0, available-caretWidth-afterBudget)
	start, beforeWidth := 0, ansi.StringWidth(before)
	leading := ""
	if beforeWidth > beforeBudget {
		leading = "…"
		beforeBudget = max(0, beforeBudget-1)
		iterator := uniseg.NewGraphemes(before)
		for iterator.Next() {
			_, end := iterator.Positions()
			beforeWidth -= iterator.Width()
			start = end
			if beforeWidth <= beforeBudget {
				break
			}
		}
	}
	content := leading + before[start:]
	remaining := max(0, available-ansi.StringWidth(content)-caretWidth)
	return prefix + content + searchCaretStyle.Render(caret) + fit(tail, remaining)
}
