package main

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
}

func layoutFor(width int) tableLayout {
	layout := tableLayout{showDate: width >= 84, sizeX: 8, dateX: 21, nameX: 21}
	if layout.showDate {
		layout.nameX = 33
	}
	layout.nameWidth = max(0, width-layout.nameX-1)
	return layout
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
	size := mode.heading("大小", sizeColumn)
	header := strings.Repeat(" ", layout.sizeX-1) + strings.Repeat(" ", 11-ansi.StringWidth(size)) + size + "  "
	if layout.showDate {
		date := mode.heading("修改日期", dateColumn)
		header += date + strings.Repeat(" ", 10-ansi.StringWidth(date)) + "  "
	}
	return header + mode.heading("文件名", nameColumn)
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
