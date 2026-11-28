package app

import (
	"errors"
	_ "findo/internal/terminal"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/pflag"
)

// Release builds override this value with -ldflags -X.
var version = "0.10.1"

type options struct {
	browseLocation   string
	autoRefresh      bool
	paged            bool
	maxMemory        int64
	index            *indexSession
	indexRequests    []indexRequest
	indexKind        indexKind
	indexKey         string
	originalArgs     []string
	root             string
	filter           fileFilter
	find             findQuery
	findRoot         string
	apps             []string
	targets          []scanTarget
	collectPath      string
	collectExplicit  bool
	startedAt        time.Time
	previewStatePath string
	ruleRoots        []scanTarget
	directories      bool
	query            string
	initialQuery     string
	plan             *queryPlan
	catalog          *ruleCatalog
	explain          bool
	presentation     *presentationEngine
	hooks            *ruleHookEngine
	icons            string
	configFiles      []string
}

func parseOptions(args []string, out io.Writer) (options, bool, error) {
	startedAt := time.Now()
	_ = setLanguage("auto")
	appArgs, native, err := splitFindArgs(args)
	if err != nil {
		return options{}, false, err
	}
	if err := setLanguage(languageOption(appArgs)); err != nil {
		return options{}, false, err
	}
	flags := pflag.NewFlagSet("findo", pflag.ContinueOnError)
	flags.SetOutput(out)
	flags.SortFlags = false
	var queries []string
	var help, showVersion, explain, autoRefresh, includeCloud bool
	var collectPath string
	var rulesFiles []string
	var indexValues []string
	var rootIndexValues []string
	var memoryBudget string
	var iconMode, requestedLanguage string
	flags.StringVarP(&collectPath, "collect", "c", "", tr("收集目录；默认桌面 collect_YYYYMMDD.HHMMSS，首次按 c 创建"))
	flags.StringArrayVar(&indexValues, "index", nil, tr("保存/加载当前查询的完整匹配结果；省略路径时按根和查询生成 .fo"))
	flags.Lookup("index").NoOptDefVal = indexAuto
	flags.StringArrayVar(&rootIndexValues, "index-root", nil, tr("保存/加载来源根的完整元数据索引；省略路径时按根生成 .fo，可重复"))
	flags.Lookup("index-root").NoOptDefVal = indexAuto
	flags.StringVar(&memoryBudget, "max-memory", "", tr("Go 运行时软内存预算，例如 3GiB；默认遵循 GOMEMLIMIT，不修改 GOGC"))
	flags.BoolVar(&autoRefresh, "auto-refresh", false, tr("启动时开启文件变更自动刷新；默认关闭，Shift+R 切换"))
	flags.StringArrayVarP(&queries, "query", "q", nil, tr("查询表达式；支持 rule:、size:、时间、or、! 和括号；重复按 AND 组合"))
	flags.BoolVar(&includeCloud, "include-cloud", false, tr("包含云存储；默认隐式添加 !Library/CloudStorage 查询条件"))
	flags.BoolVar(&explain, "explain", false, tr("显示扫描目录、find 参数与补充判断，不进入 TUI"))
	flags.StringArrayVar(&rulesFiles, "rules-file", nil, tr("加载 YAML/JSON 规则和展示配置，可重复；默认读取 ~/.config/findo/rules.yaml"))
	flags.StringVar(&iconMode, "icons", "emoji", tr("图标模式：emoji、text 或 none"))
	flags.StringVar(&requestedLanguage, "lang", "auto", tr("界面语言：auto、en、zh-CN 或 zh-TW；默认跟随系统"))
	flags.BoolVarP(&help, "help", "h", false, tr("显示帮助"))
	flags.BoolVarP(&showVersion, "version", "v", false, tr("显示版本"))
	flags.Usage = func() {
		fmt.Fprintln(out, tr("findo — 查找、预览、选择、清理、收集"))
		fmt.Fprintln(out, tr("\n用法：findo [目录 ...] [find 查询参数] [-q '表达式']"))
		fmt.Fprintln(out, "      findo update")
		fmt.Fprintln(out, "      findo rule list | sources | update | add <url> | del <url>")
		fmt.Fprintln(out, "      findo cleanup ~/Program")
		fmt.Fprintln(out, tr("\n示例：findo ~/Downloads -q '(.mp4 or .pdf) size:+1G mtime:+7d !backup'"))
		fmt.Fprintln(out, "      findo ~/Downloads ~/Program -q 'rule:doc or .mp4 or rule:photo'")
		fmt.Fprintln(out, "      findo -q 'rule:wework' -c ~/Desktop/work-collect")
		fmt.Fprintln(out, "      findo ~/Program -q '(rule:node_modules or rule:venv) size:+100M'")
		fmt.Fprintln(out, "      findo ~/Downloads -iname '*.mp4' -size +100M -q '!backup'")
		fmt.Fprintln(out, "      findo ~/Downloads -q 'rule:doc or rule:wework' --explain")
		fmt.Fprintln(out, "      findo ~ --index-root -q 'rule:doc'")
		fmt.Fprintln(out, "      findo ~ --index -q 'rule:doc'")
		fmt.Fprintln(out, "      findo rule list")
		fmt.Fprintln(out, tr("\n原生 find 条件与整个 query 按 AND 组合，包含固定路径的规则分支。"))
		fmt.Fprintln(out, tr("正则、目录汇总大小等由补充判断保证与列表搜索一致。"))
		fmt.Fprintln(out, tr("已移除 --rule、--include、--exclude、--type 和 -x；使用 query 或原生 find。"))
		fmt.Fprintln(out, tr("默认递归扫描当前目录，按大小从大到小排列。"))
		fmt.Fprintln(out, tr("空格选中 · h/l 层级 · p 预览 · c 收集 · d 删除 · u 撤回 · / 搜索 · ? 帮助"))
		fmt.Fprintln(out)
		flags.PrintDefaults()
	}
	if err := flags.Parse(appArgs); err != nil {
		return options{}, false, err
	}
	if help {
		flags.Usage()
		return options{}, true, nil
	}
	if showVersion {
		fmt.Fprintln(out, "findo "+version)
		return options{}, true, nil
	}
	maximumMemory, err := parseMemoryBudget(memoryBudget)
	if err != nil {
		return options{}, false, err
	}
	configuration, err := loadConfiguration(rulesFiles)
	if err != nil {
		return options{}, false, err
	}
	presets := configuration.Presets
	catalog, err := newRuleCatalog(presets)
	if err != nil {
		return options{}, false, err
	}
	if !flags.Changed("icons") && os.Getenv("TERM") == "dumb" {
		iconMode = "text"
	}
	if iconMode != "emoji" && iconMode != "text" && iconMode != "none" {
		return options{}, false, fmt.Errorf("%s", tr("--icons 支持 emoji、text 或 none"))
	}
	presenter, err := newPresentationEngine(configuration, catalog)
	if err != nil {
		return options{}, false, err
	}
	if len(indexValues) > 0 && len(rootIndexValues) > 0 {
		return options{}, false, fmt.Errorf("%s", tr("不能同时使用 --index 和 --index-root"))
	}
	kind := indexQuery
	values := indexValues
	if len(rootIndexValues) > 0 {
		kind, values = indexRoot, rootIndexValues
	}
	indexRequests, inputRoots, loadedRoots, autoIndex, err := splitIndexInputs(values, flags.Args())
	if err != nil {
		return options{}, false, err
	}
	if len(values) == 0 && len(indexRequests) > 0 {
		kind = indexRequests[0].meta.kind()
	}
	for _, request := range indexRequests {
		if request.existing && request.meta.kind() != kind {
			return options{}, false, fmt.Errorf(tr("索引类型与参数不符：%s；完整根索引使用 --index-root，查询结果索引使用 --index"), request.path)
		}
	}
	expression := ""
	for _, value := range queries {
		if expression == "" {
			expression = value
		} else {
			expression = "(" + expression + ") (" + value + ")"
		}
	}
	if !includeCloud {
		if strings.TrimSpace(expression) == "" {
			expression = "!Library/CloudStorage"
		} else {
			expression = "(" + expression + ") !Library/CloudStorage"
		}
	}
	native, nativeFilter, err := deferNativeSizes(native)
	if err != nil {
		return options{}, false, err
	}
	originalPlan, err := newQueryPlan(expression, catalog, native)
	if err != nil {
		return options{}, false, err
	}
	initialQuery := nativeFilter
	if queryNeedsDirectorySize(originalPlan.node) {
		parsed, err := parseSearchWithRules(expression, catalog, true)
		if err != nil {
			return options{}, false, err
		}
		candidate, residual := splitSizeFilter(parsed.node)
		expression, err = formatFilterQuery(candidate, nil)
		if err != nil {
			return options{}, false, err
		}
		filter, err := formatFilterQuery(residual, nil)
		if err != nil {
			return options{}, false, err
		}
		if filter != "" {
			if initialQuery == "" {
				initialQuery = filter
			} else {
				initialQuery = "(" + initialQuery + ") (" + filter + ")"
			}
		}
	}
	if initialQuery != "" {
		if _, err := parseSearchWithRules(initialQuery, catalog, true); err != nil {
			return options{}, false, err
		}
	}
	plan := originalPlan
	if expression != originalPlan.query {
		plan, err = newQueryPlan(expression, catalog, native)
		if err != nil {
			return options{}, false, err
		}
	}
	plan.presentation = presenter
	plan.keepChildren = initialQuery != "" || plan.tree != nil
	plan.forceDirectories = initialQuery != "" && queryHasType(originalPlan.node) && queryCouldMatchDirectory(originalPlan.node)
	native = plan.native
	if plan.needsRoots() {
		if len(inputRoots) == 0 && len(loadedRoots) > 0 {
			plan.roots = loadedRoots
		} else {
			plan.roots, err = parseScanRoots(inputRoots, native.active() || queryUsesFindPaths(plan.node))
		}
		if err != nil {
			return options{}, false, err
		}
	}
	opts := options{presentation: presenter, hooks: newRuleHookEngine(configuration), icons: iconMode, configFiles: configuration.Files, find: native, query: expression, initialQuery: initialQuery, plan: plan, catalog: catalog, explain: explain, startedAt: startedAt, ruleRoots: plan.roots}
	opts.indexKind = kind
	opts.maxMemory = maximumMemory
	opts.autoRefresh = autoRefresh
	parsed, _ := parseSearchWithRules(expression, catalog, true)
	opts.apps = referencedRules(parsed.node)
	loadedIndex := len(indexRequests) > 0
	for _, request := range indexRequests {
		loadedIndex = loadedIndex && request.existing
	}
	if loadedIndex && kind == indexRoot {
		// Explicit .fo roots define the boundary. Discover rule projects against
		// the loaded inventory in the background, after the cached first screen.
		opts.targets = append([]scanTarget(nil), loadedRoots...)
		opts.directories = plan.forceDirectories || native.includesDirectories() || queryHasType(plan.node) && queryCouldMatchDirectory(plan.node)
		for _, binding := range positiveBindings(plan.node) {
			opts.directories = opts.directories || binding.rule.Entry == "directory" || binding.guard && binding.guardKind == "directory"
		}
	} else {
		tasks, err := plan.resolve()
		if err != nil {
			return options{}, false, err
		}
		for _, task := range tasks {
			opts.targets = append(opts.targets, task.target)
			opts.directories = opts.directories || task.find.includesDirectories() || task.target.rule.Entry == "directory"
		}
	}

	if len(opts.targets) > 0 {
		opts.root, opts.findRoot = opts.targets[0].root, opts.targets[0].findRoot
	}
	if len(opts.targets) == 0 && len(plan.roots) > 0 {
		opts.root, opts.findRoot = plan.roots[0].root, plan.roots[0].findRoot
	}
	opts.collectExplicit = flags.Changed("collect")
	if opts.collectExplicit {
		opts.collectPath, err = resolveCollectPath(collectPath)
	} else {
		opts.collectPath, err = defaultCollectPath(startedAt)
	}
	if err != nil {
		return options{}, false, err
	}
	if err := configureIndexOptions(&opts, indexRequests, autoIndex, inputRoots, args); err != nil {
		return options{}, false, err
	}
	configDirectory, err := os.UserConfigDir()
	if err != nil {
		return options{}, false, err
	}
	opts.previewStatePath = filepath.Join(configDirectory, "findo", "preview-window.json")
	return opts, false, nil
}

func parseScanRoots(values []string, preserveFindSpelling bool) ([]scanTarget, error) {
	if len(values) == 0 {
		values = []string{"."}
	}
	var roots []scanTarget
	seen := make(map[string]bool)
	for _, value := range values {
		if value == "" {
			return nil, fmt.Errorf("%s", tr("扫描目录不能为空"))
		}
		if value == "~" || strings.HasPrefix(value, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			value = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(value, "~"), "/"))
		}
		root, err := canonicalDirectory(value)
		if err != nil {
			return nil, err
		}
		key := root
		if preserveFindSpelling {
			key += "\x00" + value
		}
		if !seen[key] {
			seen[key] = true
			roots = append(roots, scanTarget{root: root, findRoot: value})
		}
	}
	return roots, nil
}

func canonicalDirectory(root string) (string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf(tr("无法访问目录：%w"), err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf(tr("无法访问目录：%w"), err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf(tr("请指定目录：%s"), root)
	}
	return root, nil
}

func (opts options) scanLocation() string {
	if opts.browseLocation != "" {
		return opts.browseLocation
	}
	var roots []string
	seen := map[string]bool{}
	for _, target := range opts.targets {
		if !seen[target.root] {
			seen[target.root] = true
			roots = append(roots, compactHomePath(target.root))
		}
	}
	if opts.query != "" {
		return fmt.Sprintf(tr("查询：%s · %d 个扫描目录"), opts.query, len(roots))
	}
	if len(roots) > 1 {
		return fmt.Sprintf(tr("扫描根（%d）：%s"), len(roots), strings.Join(roots, " · "))
	}
	if len(roots) == 1 {
		return roots[0]
	}
	return opts.root
}

// Run parses CLI arguments and runs the interactive cleaner.
func Run(args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "cleanup" {
		args = append([]string{"-q", "rule:cleanup"}, args[1:]...)
	}
	if len(args) > 0 && args[0] == "rule" {
		return runRuleCommand(args[1:], out)
	}
	if len(args) > 0 && args[0] == "update" {
		return runUpdate(args[1:], out)
	}
	opts, done, err := parseOptions(args, out)
	if err != nil || done {
		return err
	}
	if opts.explain {
		if opts.initialQuery != "" {
			fmt.Fprintf(out, tr("初始列表过滤：%s（清除 / 搜索可查看全部候选项）\n"), opts.initialQuery)
		}
		if len(opts.indexRequests) > 0 {
			for _, request := range opts.indexRequests {
				fmt.Fprintf(out, "index: %s\n", request.path)
				fmt.Fprintf(out, "  mode: %s\n", opts.indexKind)
				if request.existing {
					fmt.Fprintln(out, "  state: load existing")
				} else {
					fmt.Fprintln(out, "  state: build new")
				}
				for _, root := range request.meta.Roots {
					fmt.Fprintf(out, "  %s\n", root.Path)
				}
			}
			_, err := fmt.Fprintf(out, "query: %s\n", opts.query)
			return err
		}
		return opts.plan.explain(out)
	}
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("%s", tr("当前版本面向 macOS，使用系统废纸篓、Quick Look、Finder 和剪贴板"))
	}
	restoreBudget := applyMemoryBudget(opts.maxMemory)
	defer restoreBudget()
	opts.paged = true
	indexes, err := openIndexSession(opts)
	if err != nil {
		return err
	}
	defer indexes.Close()
	if indexes != nil {
		indexes.attach(&opts)
	}
	initial := newModel(opts)
	defer initial.cancelScan()
	defer initial.preview.Close()
	// Start before discovery so changes during the first scan are reconciled.
	if opts.autoRefresh {
		initial.watcher, initial.watchError = newLiveWatcher(opts)
	}
	defer initial.watcher.Close()
	if initial.watcher != nil && initial.opts.plan != nil {
		// CLI validation resolves sources before the watcher exists. Discover
		// them again under observation so that startup gap cannot hide a root.
		initial.opts.plan.resolution = nil
	}
	final, err := tea.NewProgram(initial, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithOutput(out)).Run()
	if result, ok := final.(model); ok {
		result.cancelScan()
		result.closePendingScanStore()
		result.closeUndoJournals()
		result.preview.Close()
		result.watcher.Close()
		_ = saveQueryHistory(result.opts.previewStatePath, result.queryHistory)
		if result.viewCancel != nil {
			result.viewCancel()
		}
		if command := result.saveStartupPreview(); command != nil {
			command()
		}
		if result.rows != nil {
			err = errors.Join(err, indexes.Close())
			err = errors.Join(err, result.rows.Close())
		}
		_, printErr := fmt.Fprintln(out, result.cleanupSummary())
		if err == nil {
			err = printErr
		}
	}
	initial.watcher.Close()
	err = errors.Join(err, indexes.Close())
	if indexes != nil {
		err = errors.Join(err, indexes.printSummary(out))
	}
	return err
}
