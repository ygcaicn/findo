package app

import (
	"fmt"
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
	accentStyle        = lipgloss.NewStyle().Bold(true)
	mutedStyle         = lipgloss.NewStyle()
	textStyle          = lipgloss.NewStyle()
	titleStyle         = accentStyle
	focusStyle         = lipgloss.NewStyle().Reverse(true).Bold(true)
	checkStyle         = lipgloss.NewStyle().Bold(true)
	searchCaretStyle   = lipgloss.NewStyle().Reverse(true)
	searchContextStyle = lipgloss.NewStyle().Reverse(true).Bold(true)
	errorStyle         = lipgloss.NewStyle().Bold(true).Underline(true)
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
	if bytes < 0 {
		return "—"
	}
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
	if m.treeEnabled() && !m.treeRendering {
		return m.treeView()
	}
	if m.rows != nil {
		return m.sqliteView()
	}
	if m.startupCached && m.sqliteStats != nil {
		stats := *m.sqliteStats
		stats.rank = m.cursor
		// Cached totals describe the saved query; edits filter only loaded rows.
		if m.query != m.appliedQuery {
			stats.visible = len(m.visible)
		}
		stats.selected, stats.selectedBytes, stats.selectedVisible = len(m.selected), 0, 0
		stats.selectedBytesKnown = true
		for path := range m.selected {
			if index, ok := m.pathIndex[path]; ok {
				stats.selectedBytes += m.files[index].size
				if index < len(m.visibility) && m.visibility[index] {
					stats.selectedVisible++
				}
			} else {
				stats.selectedBytesKnown = false
			}
		}
		m.sqliteStats = &stats
	}
	if m.width < minimumWidth || m.height < minimumHeight {
		return fit(tr("请将终端调整到至少 48×12；q 退出"), m.width)
	}
	if m.help {
		return m.helpView()
	}
	width := m.width - 2
	var lines []string
	activity := ""
	if m.scanning || m.fileOperationBusy() || m.viewWorking || m.selectionWorking {
		frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
		activity = "  " + frames[m.frame%len(frames)]
	}
	lines = append(lines, titleStyle.Render(m.headerLine(tr(" FINDO · 查找 · 预览 · 选择 · 清理 · 收集")+activity, width)))
	lines = append(lines, " "+mutedStyle.Render(fit(safeText(m.opts.scanLocation()), width)))
	total := m.totalBytes
	var selectedBytes int64
	entryLabel := tr("文件")
	if language() == "en" {
		entryLabel = "files"
	}
	if m.opts.directories || m.directoryCount > 0 {
		entryLabel = tr("项")
	}
	selectedVisible := 0
	visibleDirectories := m.visibleDirectoryCount
	for path := range m.selected {
		if index, ok := m.pathIndex[path]; ok {
			selectedBytes += m.files[index].size
			if index < len(m.visibility) && m.visibility[index] {
				selectedVisible++
			}
		}
	}
	visible, totalCount := len(m.visible), len(m.files)
	if m.sqliteStats != nil {
		visible, totalCount = m.sqliteStats.visible, m.sqliteStats.total
	}
	if m.startupCached && m.query == "" {
		visibleDirectories = m.directoryCount
	}
	visibleFiles := max(0, visible-visibleDirectories)
	totalText := formatBytes(total)
	if m.totalBytesPartial {
		totalText += "+"
	}
	summary := fmt.Sprintf("%d/%d %s · %s · %s", visible, totalCount, entryLabel, totalText, m.sort)
	if entryLabel == tr("项") && (m.sqliteStats == nil || m.query == "") {
		summary += fmt.Sprintf(tr(" · 文件 %d · 目录 %d"), visibleFiles, visibleDirectories)
	}
	selectedCount := len(m.selected)
	knownBytes := true
	if m.sqliteStats != nil {
		selectedCount = m.sqliteStats.selected
		selectedBytes = m.sqliteStats.selectedBytes
		selectedVisible = m.sqliteStats.selectedVisible
		knownBytes = m.sqliteStats.selectedBytesKnown
	}
	if selectedCount > 0 {
		if knownBytes {
			summary += fmt.Sprintf(tr(" · 已选 %d (%s)"), selectedCount, formatBytes(selectedBytes))
		} else {
			summary += fmt.Sprintf(tr(" · 已选 %d"), selectedCount)
		}
		if hidden := selectedCount - selectedVisible; selectedVisible >= 0 && hidden > 0 {
			summary += fmt.Sprintf(tr("，含隐藏 %d"), hidden)
		}
	}
	lines = append(lines, " "+accentStyle.Render(fit(summary, width)), "")
	layout := m.tableLayout()
	nameHeading := tr("文件名")
	if entryLabel == tr("项") {
		nameHeading = tr("名称 / 项目")
	}
	header := layout.headerName(m.sort, nameHeading)
	lines = append(lines, " "+mutedStyle.Render(fit(header, width)))
	rows := m.pageSize()
	for row := 0; row < rows; row++ {
		index := m.offset + row
		if index >= len(m.visible) {
			if row == 0 {
				empty := tr("没有匹配的文件；r 重新扫描，Esc 清除搜索")
				if m.scanning {
					empty = tr("正在扫描目录…")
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
		if file.groupSelection == 1 {
			check = "◐"
		}
		prefix := cursor + " " + check + "  "
		line := prefix
		if layout.iconWidth > 0 {
			marks := fit(m.opts.presentation.marks(file, m.opts.icons), layout.iconWidth)
			line += marks + strings.Repeat(" ", max(0, layout.iconWidth-ansi.StringWidth(marks))) + "  "
		}
		line += fmt.Sprintf("%11s  ", file.sizeText())
		if layout.showDate {
			if file.modified.IsZero() {
				line += "         —  "
			} else {
				line += file.modified.Format("2006-01-02") + "  "
			}
		}
		name := file.displayName()
		secondary := ""
		if file.presentation.ready {
			name = file.presentation.name
			secondary = file.presentation.secondary
		} else {
			if label, ok := m.fallbackNames[file.path]; ok {
				name = label
			}
		}
		name = safeText(name)
		if file.groupKey != "" {
			name = "▸ " + name
		}
		name = fit(name, layout.nameWidth)
		nameWidth := ansi.StringWidth(name)
		remaining := layout.nameWidth - nameWidth
		if secondary != "" && remaining > 3 {
			context := fit(" · "+safeText(secondary), remaining)
			name += mutedStyle.Render(context)
			nameWidth += ansi.StringWidth(context)
		}
		line += name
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
	detail, path := tr("当前项：—"), tr("路径：—")
	if file, ok := m.focusedFile(); ok {
		kind := tr("文件")
		if file.isDirectory() {
			kind = tr("整目录")
		}
		if file.groupKey != "" {
			kind = tr("聚合")
		}
		rank := m.cursor
		if m.sqliteStats != nil {
			rank = m.sqliteStats.rank
		}
		detail = fmt.Sprintf("[%d/%d] %s", rank+1, visible, kind)
		if file.covered > 0 {
			detail += fmt.Sprintf(tr(" · 含 %d 个命中子项"), file.covered)
		}
		if file.presentation.tip != "" {
			detail += " · " + file.presentation.tip
		}
		if badges := m.opts.presentation.badgeLabels(file); badges != "" {
			detail += " · " + badges
		}
		path = tr("路径：") + safeText(file.path)
		if file.groupKey != "" {
			path = tr("路径：") + safeText(m.opts.browseLocation+" / "+file.name)
		}
	}
	if m.query != "" {
		detail += " · Query: " + safeText(m.query)
	}
	if m.navigationCount > 0 {
		detail += fmt.Sprintf(tr(" · 跳转步数：%d"), m.navigationCount)
	}
	lines = append(lines, " "+mutedStyle.Render(fit(detail, width)), " "+mutedStyle.Render(fit(path, width)))
	statusStyle := mutedStyle
	scanProgress := m.listProgress
	if m.scanProgress != nil {
		scanProgress = m.scanProgress
	}
	if m.scanning && scanProgress != nil && !m.fileOperationBusy() {
		label := tr("正在扫描 · 已发现 %d 项 · 部分结果 · Esc 取消")
		if m.opts.index != nil {
			label = tr("正在后台加载/更新索引 · 已发现 %d 项 · Esc 取消")
		}
		if scanProgress.phase.Load() > 0 {
			label = tr("正在准备列表 · 已处理 %d 项 · Esc 取消")
		}
		m.status = fmt.Sprintf(label, scanProgress.processed.Load())
	}
	if m.viewWorking && !m.fileOperationBusy() {
		if m.listProgress.phase.Load() == 1 {
			m.status = tr("正在排序/搜索 · 等待首批结果 · Esc 取消")
		} else {
			m.status = fmt.Sprintf(tr("正在准备列表 · 已处理 %d 项 · Esc 取消"), m.listProgress.processed.Load())
		}
	}
	if m.selectionWorking {
		m.status = tr("正在准备选择 · 列表仍可移动")
	}
	if m.statusErr {
		statusStyle = errorStyle
	}
	lines = append(lines, " "+statusStyle.Render(fit(safeText(m.status), width)))
	if m.searching {
		hint := tr("正在搜索输入 · ↑/↓ 历史 · ←/→ 光标 · Enter 应用 · Esc 撤销 · Ctrl+U 清空")
		hintStyle := mutedStyle
		if m.searchError != nil {
			hint = tr("搜索错误：") + safeText(m.searchError.Error()) + tr(" · 保留上次有效结果")
			hintStyle = errorStyle
		}
		lines = append(lines,
			" "+searchContextStyle.Render(tr(" 搜索输入 "))+" "+m.searchInputView(max(0, width-ansi.StringWidth(tr(" 搜索输入 "))-1)),
			" "+hintStyle.Render(fit(hint, width)),
		)
	} else {
		help := tr("j/k 移动 · 空格选中 · J/K 连选 · p 预览 · c 收集 · d 删除 · u 撤回")
		if m.treeEnabled() {
			help = tr("▸ 可进入下级 · h/l 层级 · j/k 移动 · 空格选中 · p 预览 · d 删除 · u 撤回")
		}
		if m.textSelecting {
			help = tr("文字选择：鼠标拖选 · Cmd+C 复制 · m 恢复鼠标操作")
		}
		lines = append(lines,
			" "+textStyle.Render(fit(help, width)),
			" "+mutedStyle.Render(fit(tr("m 文字选择 · x 打开 · o 定位 · y 复制路径 · / 搜索 · a 全选 · s 排序 · r 刷新 · ? 帮助 · q 退出"), width)),
		)
	}
	return strings.Join(lines, "\n")
}

func (m model) headerLine(title string, width int) string {
	details := m.autoRefreshLabel() + " · " + m.processUsage.label()
	titleWidth := width - ansi.StringWidth(details) - 2
	if titleWidth >= ansi.StringWidth(" FINDO") {
		return fit(title, titleWidth) + "  " + details
	}
	return fit(" "+details, width)
}

func (m model) helpView() string {
	lines := []string{tr("FINDO · 快捷键"), "", tr("↑/↓ 或 j/k       移动光标；100j/100k 跳转"), tr("PgUp/PgDn         翻页；Home/End 或 g/G 到首尾"), tr("鼠标              单击定位 / 点圆圈选中 / 双击预览 / 滚轮滚动"), tr("m                 切换文字选择：拖选后 Cmd+C 复制，再按 m 恢复鼠标"), tr("点击表头          按大小 / 修改日期 / 文件名排序，再点切换升降序"), tr("p                 打开 / 关闭当前项预览；Enter 进入聚合或预览"), tr("空格 / Tab        选中 / 取消选中当前项"), tr("Shift+↑↓ / J/K    连续选中；Shift+Home/End 选到首尾"), tr("d / Backspace     将已选文件移入废纸篓；未选则处理当前项"), tr("c                 将已选文件移动到收集目录；未选则处理当前项"), tr("u                 撤回上一次收集或删除（合计最多 100 步）"), tr("o                 在 Finder 中定位当前文件"), tr("x                 用系统默认应用打开当前项（open）"), tr("y                 复制当前文件的完整路径"), tr("a                 全选 / 取消选择搜索结果"), tr("/                 路径/属性搜索：空格 AND、or、!、()、match:、re:"), tr("搜索前缀          size:+1G · mtime:-7 · mmin:-30 · atime/amin · ctime/cmin · btime/bmin · type:f/d"), tr("s                 切换大小 / 名称 / 修改时间的升降序"), tr("r                 重新扫描（保留仍存在的选择）"), tr("Shift+R           开启 / 关闭自动刷新（默认关闭）"), tr("Esc               关闭预览 / 取消扫描 / 清除搜索 / 清空选择"), tr("q                 关闭预览；未打开预览时退出"), tr("Ctrl+C            退出"), "", tr("搜索不会清除已选文件，Backspace 包括隐藏的已选项。"), tr("预览：空格选中，空格+方向键连选；Esc/p/q 关闭。"), tr("文件大小为逻辑大小；移入废纸篓后仍会占用磁盘。"), tr("? / Esc / Enter 返回")}
	var output []string
	if m.treeEnabled() {
		lines = append(lines[:4], append([]string{tr("h/← 返回 · l/→ 进入聚合；右键或 Enter 进入")}, lines[4:]...)...)
	}
	for index, line := range lines[:min(len(lines), m.height)] {
		style := textStyle
		if index == 0 {
			style = titleStyle
			line = m.headerLine(line, m.width-2)
		}
		output = append(output, " "+style.Render(fit(line, m.width-2)))
	}
	return strings.Join(output, "\n")
}
