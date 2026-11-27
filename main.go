package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/pflag"
)

const version = "0.6.0"

type options struct {
	root     string
	filter   fileFilter
	find     findQuery
	findRoot string
}

func parseOptions(args []string, out io.Writer) (options, bool, error) {
	flags := pflag.NewFlagSet("fileclean", pflag.ContinueOnError)
	flags.SetOutput(out)
	flags.SortFlags = false
	flags.SetNormalizeFunc(func(_ *pflag.FlagSet, name string) pflag.NormalizedName {
		if name == "type" {
			name = "include"
		}
		return pflag.NormalizedName(name)
	})
	var values, excluded []string
	var help, showVersion bool
	flags.StringSliceVarP(&values, "include", "t", nil, "包含的扩展名，逗号分隔，可重复；默认 '*'（所有类型）")
	flags.StringSliceVarP(&excluded, "exclude", "x", nil, "排除的扩展名，优先于 include；逗号分隔，可重复")
	flags.BoolVarP(&help, "help", "h", false, "显示帮助")
	flags.BoolVarP(&showVersion, "version", "v", false, "显示版本")
	flags.Usage = func() {
		fmt.Fprintln(out, "fileclean — macOS 文件清理 TUI")
		fmt.Fprintln(out, "\n用法：fileclean [目录] [find 查询参数] [--include 类型,...] [--exclude 类型,...]")
		fmt.Fprintln(out, "\n示例：fileclean ~/Downloads --exclude jpg,png")
		fmt.Fprintln(out, "      fileclean . --include zip,dmg,mp4 --exclude dmg")
		fmt.Fprintln(out, "      fileclean . --include '*' --exclude log")
		fmt.Fprintln(out, "      fileclean ~/Downloads -type f -iname '*.mp4' -size +100M -mtime +30")
		fmt.Fprintln(out, "      fileclean . -maxdepth 3 \\( -name '*.zip' -o -name '*.dmg' \\) --exclude dmg")
		fmt.Fprintln(out, "\n兼容系统 find 的查询 / 遍历参数；不执行 -delete / -exec 等动作。")
		fmt.Fprintln(out, "\n-t / --type 是 --include 的别名；'*' 请加引号，避免 shell 展开。")
		fmt.Fprintln(out, "\n默认递归扫描当前目录，按文件大小从大到小排列。")
		fmt.Fprintln(out, "空格/l 选中 · p 预览 · d/Backspace 移入废纸篓")
		fmt.Fprintln(out, "鼠标：单击定位 · 点选框选择 · 双击预览 · 滚轮滚动 · 点击表头排序")
		fmt.Fprintln(out, "o Finder 定位 · c 复制路径 · ? 完整按键帮助")
		fmt.Fprintln(out)
		flags.PrintDefaults()
	}
	appArgs, query, err := splitFindArgs(args)
	if err != nil {
		return options{}, false, err
	}
	if err := flags.Parse(appArgs); err != nil {
		return options{}, false, err
	}
	if help {
		flags.Usage()
		return options{}, true, nil
	}
	if showVersion {
		fmt.Fprintln(out, "fileclean "+version)
		return options{}, true, nil
	}
	if flags.Changed("include") && len(values) == 0 {
		return options{}, false, fmt.Errorf("--include 需要至少一个扩展名，或 '*' 表示所有类型")
	}
	if flags.Changed("exclude") && len(excluded) == 0 {
		return options{}, false, fmt.Errorf("--exclude 需要至少一个扩展名")
	}
	if flags.NArg() > 1 {
		return options{}, false, fmt.Errorf("只能指定一个扫描目录")
	}
	root := "."
	if flags.NArg() == 1 {
		root = flags.Arg(0)
	}
	if root == "~" || strings.HasPrefix(root, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return options{}, false, err
		}
		root = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(root, "~"), "/"))
	}
	findRoot := root
	root, err = filepath.Abs(root)
	if err != nil {
		return options{}, false, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return options{}, false, fmt.Errorf("无法访问目录：%w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return options{}, false, fmt.Errorf("无法访问目录：%w", err)
	}
	if !info.IsDir() {
		return options{}, false, fmt.Errorf("请指定目录：%s", root)
	}
	types, err := parseTypes(values)
	if err != nil {
		return options{}, false, err
	}
	excludeTypes, err := parseTypes(excluded)
	if err != nil {
		return options{}, false, err
	}
	return options{root: root, filter: fileFilter{include: types, exclude: excludeTypes}, find: query, findRoot: findRoot}, false, nil
}

func run(args []string, out io.Writer) error {
	opts, done, err := parseOptions(args, out)
	if err != nil || done {
		return err
	}
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("当前版本面向 macOS，使用系统废纸篓、Quick Look、Finder 和剪贴板")
	}
	initial := newModel(opts)
	defer initial.cancelScan()
	defer initial.preview.Close()
	final, err := tea.NewProgram(initial, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithOutput(out)).Run()
	if result, ok := final.(model); ok {
		result.cancelScan()
		result.preview.Close()
		_, printErr := fmt.Fprintln(out, result.cleanupSummary())
		if err == nil {
			err = printErr
		}
	}
	return err
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "fileclean:", err)
		os.Exit(1)
	}
}
