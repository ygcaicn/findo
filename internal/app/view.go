package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	minimumWidth  = 48
	minimumHeight = 12
	fileListTop   = 5
)

var (
	// Inherit the terminal's readable foreground and background in both light
	// and dark themes. Reverse uses those same defaults for the focused row.
	accentStyle = lipgloss.NewStyle().Bold(true)
	mutedStyle  = lipgloss.NewStyle()
	textStyle   = lipgloss.NewStyle()
	titleStyle  = accentStyle
	focusStyle  = lipgloss.NewStyle().Reverse(true).Bold(true)
	checkStyle  = lipgloss.NewStyle().Bold(true)
	errorStyle  = lipgloss.NewStyle().Bold(true).Underline(true)
)

// File names and system errors may contain terminal control characters.
func safeText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return '�'
		}
		return r
	}, strings.ToValidUTF8(value, "�"))
}

func fit(value string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(value, width, "…")
}

func formatBytes(bytes int64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	value := float64(bytes)
	for _, unit := range units {
		value /= 1024
		if value < 1024 || unit == units[len(units)-1] {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return ""
}

func (m model) View() string {
	if m.width < minimumWidth || m.height < minimumHeight {
		return fit("请将终端调整到至少 48×12；q 退出", m.width)
	}
	if m.help {
		return m.helpView()
	}
	width := m.width - 2
	var lines []string
	activity := ""
	if m.scanning || m.trashing || m.restoring {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		activity = "  " + frames[m.frame%len(frames)]
	}
	lines = append(lines, titleStyle.Render(" FILECLEAN")+mutedStyle.Render("  · 大文件优先"+activity))
	lines = append(lines, " "+mutedStyle.Render(fit(safeText(m.opts.root), width)))
	var total, selectedBytes int64
	selectedVisible := 0
	for _, file := range m.files {
		total += file.size
		if m.selected[file.path] {
			selectedBytes += file.size
		}
	}
	for _, index := range m.visible {
		if m.selected[m.files[index].path] {
			selectedVisible++
		}
	}
	summary := fmt.Sprintf("%d/%d 文件 · %s · %s", len(m.visible), len(m.files), formatBytes(total), m.sort)
	if len(m.selected) > 0 {
		summary += fmt.Sprintf(" · 已选 %d (%s)", len(m.selected), formatBytes(selectedBytes))
		if hidden := len(m.selected) - selectedVisible; hidden > 0 {
			summary += fmt.Sprintf("，含隐藏 %d", hidden)
		}
	}
	lines = append(lines, " "+accentStyle.Render(fit(summary, width)), "")
	layout := layoutFor(m.width)
	lines = append(lines, " "+mutedStyle.Render(fit(layout.header(m.sort), width)))
	rows := m.pageSize()
	for row := 0; row < rows; row++ {
		index := m.offset + row
		if index >= len(m.visible) {
			if row == 0 {
				empty := "没有匹配的文件；r 重新扫描，Esc 清除搜索"
				if m.scanning {
					empty = "正在扫描目录…"
				}
				lines = append(lines, " "+mutedStyle.Render(fit(empty, width)))
			} else {
				lines = append(lines, "")
			}
			continue
		}
		file := m.files[m.visible[index]]
		cursor, check := " ", "○"
		if index == m.cursor {
			cursor = "›"
		}
		if m.selected[file.path] {
			check = "●"
		}
		prefix := cursor + " " + check + "  "
		line := prefix + fmt.Sprintf("%11s  ", formatBytes(file.size))
		if layout.showDate {
			line += file.modified.Format("2006-01-02") + "  "
		}
		line += fit(safeText(file.name), layout.nameWidth)
		if index == m.cursor {
			line += strings.Repeat(" ", max(0, width-ansi.StringWidth(line)))
			lines = append(lines, " "+focusStyle.Render(line))
		} else if m.selected[file.path] {
			lines = append(lines, " "+checkStyle.Render(line))
		} else {
			lines = append(lines, " "+textStyle.Render(line))
		}
	}
	lines = append(lines, "")
	detail := "目录：—"
	if file, ok := m.focusedFile(); ok {
		position := fmt.Sprintf("[%d/%d] ", m.cursor+1, len(m.visible))
		detail = position + "目录：" + safeText(filepath.Dir(file.path))
	}
	lines = append(lines, " "+mutedStyle.Render(fit(detail, width)))
	statusStyle := mutedStyle
	if m.statusErr {
		statusStyle = errorStyle
	}
	lines = append(lines, " "+statusStyle.Render(fit(safeText(m.status), width)))
	if m.searching {
		lines = append(lines,
			" "+accentStyle.Render(fit("/ "+safeText(m.query)+"▏", width)),
			" "+mutedStyle.Render(fit("Enter 应用 · Esc 撤销 · Ctrl+U 清空", width)),
		)
	} else {
		help := "j/k 移动 · l 选中 · p 预览 · d 删除 · u 撤回"
		if m.query != "" {
			help += " · /" + safeText(m.query)
		}
		lines = append(lines,
			" "+textStyle.Render(fit(help, width)),
			" "+mutedStyle.Render(fit("o Finder · c 复制路径 · / 搜索 · a 全选 · s 排序 · r 刷新 · ? 帮助 · q 退出", width)),
		)
	}
	return strings.Join(lines, "\n")
}

func (m model) helpView() string {
	lines := []string{
		"FILECLEAN · 快捷键",
		"",
		"↑/↓ 或 j/k       移动光标",
		"PgUp/PgDn         翻页；Home/End 或 g/G 到首尾",
		"鼠标              单击定位 / 点圆圈选中 / 双击预览 / 滚轮滚动",
		"点击表头          按大小 / 修改日期 / 文件名排序，再点切换升降序",
		"p / Enter         打开 / 关闭当前文件的系统预览",
		"空格 / l / Tab    选中 / 取消选中当前文件",
		"d / Backspace     将已选文件移入废纸篓；未选则处理当前项",
		"u                 撤回上一次删除（最多 100 步）",
		"o                 在 Finder 中定位当前文件",
		"c                 复制当前文件的完整路径",
		"a                 全选 / 取消选择搜索结果",
		"/                 按文件名搜索；Enter 应用，Esc 撤销",
		"s                 切换大小 / 名称 / 修改时间的升降序",
		"r                 重新扫描（保留仍存在的选择）",
		"Esc               关闭预览 / 取消扫描 / 清除搜索 / 清空选择",
		"q / Ctrl+C        退出",
		"",
		"搜索不会清除已选文件，Backspace 包括隐藏的已选项。",
		"预览面板内：j/k 移动，l 选中，d 删除，空格/Esc 关闭。",
		"文件大小为逻辑大小；移入废纸篓后仍会占用磁盘。",
		"? / Esc / Enter 返回",
	}
	var output []string
	for index, line := range lines[:min(len(lines), m.height)] {
		style := textStyle
		if index == 0 {
			style = titleStyle
		}
		output = append(output, " "+style.Render(fit(line, m.width-2)))
	}
	return strings.Join(output, "\n")
}
