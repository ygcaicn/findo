package app

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type sortColumn int

const (
	sizeColumn sortColumn = iota
	dateColumn
	nameColumn
)

// Share terminal cell positions between rendering and mouse hit testing.
type tableLayout struct {
	showDate  bool
	sizeX     int
	dateX     int
	nameX     int
	nameWidth int
	ruleWidth int
	iconWidth int
}

func layoutFor(width int) tableLayout { return layoutForIcons(width, 4) }
func layoutForIcons(width, icons int) tableLayout {
	layout := tableLayout{showDate: width >= 84, iconWidth: icons, sizeX: 6}
	if icons > 0 {
		layout.sizeX = 8 + icons
	}
	layout.dateX = layout.sizeX + 13
	layout.nameX = layout.dateX
	if layout.showDate {
		layout.nameX += 12
	}
	layout.nameWidth = max(0, width-layout.nameX-1)
	return layout
}
func (m model) tableLayout() tableLayout {
	mode := m.opts.icons
	width := 0
	if mode != "none" {
		width = max(4, m.maxMarkWidth)
		if m.markMode != mode {
			for _, file := range m.files {
				width = max(width, ansi.StringWidth(m.opts.presentation.marks(file, mode)))
			}
		}
		width = min(width, max(4, m.width/4))
	}
	return layoutForIcons(m.width, width)
}
func (layout tableLayout) columnAt(x, width int) (sortColumn, bool) {
	switch {
	case x >= layout.sizeX && x < layout.dateX:
		return sizeColumn, true
	case layout.showDate && x >= layout.dateX && x < layout.nameX:
		return dateColumn, true
	case x >= layout.nameX && x < width-1:
		return nameColumn, true
	default:
		return 0, false
	}
}

func (mode sortMode) column() sortColumn {
	switch mode {
	case nameAscending, nameDescending:
		return nameColumn
	case modifiedDescending, modifiedAscending:
		return dateColumn
	default:
		return sizeColumn
	}
}

func (mode sortMode) heading(label string, column sortColumn) string {
	if mode.column() != column {
		return label
	}
	if mode == sizeAscending || mode == nameAscending || mode == modifiedAscending {
		return label + " ↑"
	}
	return label + " ↓"
}

func (layout tableLayout) header(mode sortMode) string {
	return layout.headerName(mode, tr("文件名"))
}
func (layout tableLayout) headerName(mode sortMode, label string) string {
	header := strings.Repeat(" ", layout.sizeX-1)
	size := mode.heading(tr("大小"), sizeColumn)
	header += strings.Repeat(" ", max(0, 11-ansi.StringWidth(size))) + size + "  "
	if layout.showDate {
		date := mode.heading(tr("修改日期"), dateColumn)
		header += date + strings.Repeat(" ", max(0, 10-ansi.StringWidth(date))) + "  "
	}
	return header + mode.heading(label, nameColumn)
}

func (m *model) sortByColumn(column sortColumn) {
	var mode sortMode
	switch column {
	case sizeColumn:
		mode = sizeDescending
		if m.sort == sizeDescending {
			mode = sizeAscending
		}
	case dateColumn:
		mode = modifiedDescending
		if m.sort == modifiedDescending {
			mode = modifiedAscending
		}
	case nameColumn:
		mode = nameAscending
		if m.sort == nameAscending {
			mode = nameDescending
		}
	}
	m.setSort(mode)
}
