package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type findQuery struct {
	previewDirectory func(fileEntry, int, string)
	previewReady     func() error
	refresh          []refreshScope
	descend          []string
	omitNativeType   bool
	directories      bool
	deferCollapse    bool
	trackDepth       bool
	flags            []string
	expression       []string
}

func (q findQuery) active() bool { return len(q.flags)+len(q.expression) > 0 }

func (q findQuery) includesDirectories() bool {
	if q.directories {
		return true
	}
	groups := []bool{false}
	negated := false
	for index := 0; index < len(q.expression); index++ {
		arg := q.expression[index]
		switch arg {
		case "!", "-not":
			negated = !negated
			continue
		case "(":
			groups = append(groups, groups[len(groups)-1] != negated)
			negated = false
			continue
		case ")":
			if len(groups) > 1 {
				groups = groups[:len(groups)-1]
			}
			negated = false
			continue
		}
		if (arg == "-type" || arg == "-t") && index+1 < len(q.expression) && q.expression[index+1] == "d" && groups[len(groups)-1] == negated {
			return true
		}
		if findNeedsValue(arg) {
			index++
		}
		negated = false
	}
	return false
}

// Accept query/traversal predicates only. Values are consumed before looking
// for any other options, so a pattern such as "--exclude" stays literal.
var findValuePredicates = map[string]bool{
	"-amin": true, "-atime": true, "-anewer": true,
	"-Bmin": true, "-Btime": true, "-Bnewer": true,
	"-cmin": true, "-ctime": true, "-cnewer": true,
	"-mmin": true, "-mtime": true, "-mnewer": true, "-newer": true,
	"-name": true, "-iname": true, "-path": true, "-ipath": true,
	"-wholename": true, "-iwholename": true, "-regex": true, "-iregex": true,
	"-lname": true, "-ilname": true, "-type": true, "-t": true, "-size": true,
	"-maxdepth": true, "-mindepth": true, "-perm": true, "-flags": true,
	"-user": true, "-uid": true, "-group": true, "-gid": true,
	"-inum": true, "-links": true, "-fstype": true, "-samefile": true,
	"-xattrname": true,
}

var findBooleanPredicates = map[string]bool{
	"(": true, ")": true, "!": true, "-not": true,
	"-a": true, "-and": true, "-o": true, "-or": true,
	"-true": true, "-false": true, "-empty": true,
	"-nogroup": true, "-nouser": true, "-xdev": true, "-mount": true,
	"-prune": true, "-quit": true, "-depth": true, "-xattr": true,
	"-ignore_readdir_race": true, "-noignore_readdir_race": true,
	"-readable": true, "-writable": true, "-executable": true,
}

func findNeedsValue(arg string) bool {
	if findValuePredicates[arg] {
		return true
	}
	return len(arg) == 8 && strings.HasPrefix(arg, "-newer") &&
		strings.ContainsRune("acmB", rune(arg[6])) && strings.ContainsRune("acmBt", rune(arg[7]))
}

func findGlobalFlag(arg string) bool {
	if len(arg) < 2 || arg[0] != '-' {
		return false
	}
	for _, char := range arg[1:] {
		if !strings.ContainsRune("EHLPXds", char) {
			return false
		}
	}
	return true
}

func splitFindArgs(args []string) ([]string, findQuery, error) {
	var app, roots []string
	var query findQuery
	nativeOnly := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			nativeOnly = true
			continue
		}
		if findNeedsValue(arg) || arg == "-f" {
			if i+1 >= len(args) {
				return nil, query, fmt.Errorf(tr("%s 需要一个参数"), arg)
			}
			i++
			if (arg == "-type" || arg == "-t") && args[i] != "f" && args[i] != "d" {
				return nil, query, fmt.Errorf("%s", tr("类型只支持 f（普通文件）或 d（目录）"))
			}
			if arg == "-f" {
				roots = append(roots, args[i])
			} else {
				query.expression = append(query.expression, arg, args[i])
			}
			continue
		}
		if findGlobalFlag(arg) || (nativeOnly && arg == "-x") {
			query.flags = append(query.flags, arg)
			continue
		}
		if findBooleanPredicates[arg] {
			query.expression = append(query.expression, arg)
			// BSD find supports both -depth and -depth [+|-]n.
			if arg == "-depth" && i+1 < len(args) && findNumber(args[i+1]) {
				i++
				query.expression = append(query.expression, args[i])
			}
			continue
		}
		switch arg {
		case "-print", "-print0", "-ls", "-printx":
			// Output belongs to the TUI; preserve these actions' true value.
			query.expression = append(query.expression, "-true")
			continue
		case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls", "-printf":
			return nil, query, fmt.Errorf(tr("不支持 find 动作 %s；查询结果在 TUI 中操作，Backspace 移入废纸篓"), arg)
		}
		if !nativeOnly {
			name, _, hasValue := strings.Cut(arg, "=")
			if name == "--index" || name == "--index-root" {
				if !hasValue && i+1 < len(args) && strings.EqualFold(filepath.Ext(args[i+1]), ".fo") {
					i++
					app = append(app, name+"="+args[i])
				} else {
					app = append(app, arg)
				}
				continue
			}
			if name == "--query" || name == "-q" || name == "--rules-file" || name == "--icons" || name == "--lang" || name == "--collect" || name == "-c" || name == "--max-memory" {
				app = append(app, arg)
				if !hasValue {
					if i+1 >= len(args) {
						return nil, query, fmt.Errorf(tr("%s 需要一个参数"), arg)
					}
					i++
					app = append(app, args[i])
				}
				continue
			}
			if name == "--auto-refresh" || name == "--include-cloud" || arg == "--help" || arg == "-h" || arg == "--version" || arg == "-v" || arg == "rule list" || arg == "--explain" ||
				strings.HasPrefix(arg, "-q") || strings.HasPrefix(arg, "-c") {
				app = append(app, arg)
				continue
			}
		}
		if strings.HasPrefix(arg, "-") {
			return nil, query, fmt.Errorf(tr("不支持参数 %q；可使用系统 find 的查询参数，如 -name、-type、-size、-mtime"), arg)
		}
		roots = append(roots, arg)
	}
	if len(roots) > 0 {
		app = append(app, "--")
		app = append(app, roots...)
	}
	return app, query, nil
}

func findNumber(value string) bool {
	value = strings.TrimPrefix(strings.TrimPrefix(value, "+"), "-")
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func (q findQuery) arguments(root string) []string {
	args := append([]string(nil), q.flags...)
	if runtime.GOOS == "darwin" {
		args = append(args, "-f", root, "--")
	} else {
		args = append(args, root)
	}
	bodyStart := len(args)
	if len(q.expression) > 0 {
		args = append(args, "(")
		args = append(args, q.expression...)
		args = append(args, ")")
	}
	if !q.omitNativeType {
		if q.includesDirectories() {
			args = append(args, "(", "-type", "f", "-o", "-type", "d", ")")
		} else {
			args = append(args, "-type", "f")
		}
	}
	args = append(args, "-print0")
	if len(q.refresh) > 0 {
		body := append([]string(nil), args[bodyStart:len(args)-1]...)
		walk := findRefreshExpression(q.descend, q.refresh)
		selected := findRefreshExpression(nil, q.refresh)
		args = append(args[:bodyStart], "(", "!", "(")
		args = append(args, walk...)
		args = append(args, ")", "-prune", "-o", "(")
		args = append(args, body...)
		// Evaluate the original traversal predicates on routed ancestors too,
		// so user-supplied -prune still prevents entry into excluded trees.
		args = append(args, "(")
		args = append(args, selected...)
		args = append(args, ")", "-print0", ")", ")")
	}
	return args
}

func findRefreshExpression(ancestors []string, scopes []refreshScope) []string {
	var args []string
	add := func(pattern string) {
		if len(args) > 0 {
			args = append(args, "-o")
		}
		args = append(args, "-path", pattern)
	}
	for _, path := range ancestors {
		add(escapeFindGlob(path))
	}
	for _, scope := range scopes {
		add(escapeFindGlob(scope.path))
		if scope.tree {
			add(escapeFindGlob(strings.TrimRight(scope.path, "/")) + "/*")
		}
	}
	return args
}

type findErrorOutput struct{ data []byte }

func (output *findErrorOutput) Write(data []byte) (int, error) {
	const limit = 16384
	output.data = append(output.data, data[:min(len(data), limit-len(output.data))]...)
	return len(data), nil
}

func scanWithFind(ctx context.Context, root string, query findQuery, filter fileMatcher) scanResult {
	return streamWithFind(ctx, root, query, filter, nil)
}
func streamWithFind(ctx context.Context, root string, query findQuery, filter fileMatcher, consume func(fileEntry, int, string)) scanResult {
	var result scanResult
	if err := ctx.Err(); err != nil {
		result.err = err
		return result
	}
	includeDirectories := query.includesDirectories()
	var directoryTarget scanTarget
	if includeDirectories {
		resolvedRoot, err := canonicalDirectory(root)
		if err != nil {
			result.err = err
			return result
		}
		directoryTarget = scanTarget{root: resolvedRoot, appName: "find", rule: appRule{
			Name: tr("find 匹配目录"), Scope: "project", Entry: "directory",
			ProjectMarkers: []string{".git", "package.json", "pyproject.toml", "Cargo.toml", "Package.swift", "go.mod", "*.xcodeproj", "*.xcworkspace"},
		}}
	}
	resolvedParents := make(map[string]string)
	command := exec.CommandContext(ctx, "/usr/bin/find", query.arguments(root)...)
	var stderr findErrorOutput
	command.Stderr = &stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		result.err = err
		return result
	}
	if err := command.Start(); err != nil {
		result.err = err
		return result
	}
	emit := func(file fileEntry, depth int, findPath string) {
		result.bytes += file.size
		if consume != nil {
			consume(file, depth, findPath)
		} else {
			result.files = append(result.files, file)
		}
	}
	reader := bufio.NewReader(stdout)
	absoluteRoot, _ := filepath.Abs(root)
	type pendingDirectory struct {
		path     string
		depth    int
		findPath string
	}
	var pendingDirectories []pendingDirectory
	for {
		if err := ctx.Err(); err != nil {
			result.err = err
			break
		}
		path, readErr := reader.ReadString(0)
		if readErr != nil {
			if readErr != io.EOF {
				result.err = readErr
			}
			break
		}
		path = strings.TrimSuffix(path, "\x00")
		findPath := path
		if !filter.matches(filepath.Base(path)) {
			continue
		}
		path, err = filepath.Abs(path)
		if err != nil {
			result.recordSkip(err)
			continue
		}
		info, err := os.Lstat(path)
		if err == nil && info.Mode()&os.ModeSymlink != 0 && query.followsLink(path, root) {
			info, err = os.Stat(path)
		}
		if err != nil {
			result.recordSkip(err)
			continue
		}
		if !info.Mode().IsRegular() && !(includeDirectories && info.IsDir()) {
			continue
		}
		depth := -1
		if query.trackDepth || info.IsDir() && query.previewDirectory != nil {
			depth = relativeScanDepth(absoluteRoot, path)
		}
		if includeDirectories {
			parent := filepath.Dir(path)
			resolved, known := resolvedParents[parent]
			if !known {
				resolved, err = filepath.EvalSymlinks(parent)
				if err != nil {
					result.recordSkip(err)
					continue
				}
				resolvedParents[parent] = resolved
			}
			path = filepath.Join(resolved, filepath.Base(path))
		}
		if info.IsDir() {
			if query.previewDirectory != nil {
				entry, err := directoryEntryMetadata(ctx, path, directoryTarget)
				if err != nil {
					result.recordSkip(err)
					continue
				}
				query.previewDirectory(entry, depth, findPath)
				pendingDirectories = append(pendingDirectories, pendingDirectory{path, depth, findPath})
				continue
			}
			entry, err := directoryEntry(ctx, path, directoryTarget)
			if err != nil {
				result.recordSkip(err)
				continue
			}
			emit(entry, depth, findPath)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		info = compactFileInfo(info, filepath.Base(path))
		emit(fileEntry{path: path, name: info.Name(), size: info.Size(), modified: info.ModTime(), info: info}, depth, findPath)
	}
	if err := command.Wait(); err != nil {
		result.err = fmt.Errorf(tr("find 查询未完成：%w"), commandError(err, stderr.data))
	}
	if ctx.Err() != nil {
		result.err = ctx.Err()
	}
	if len(pendingDirectories) > 0 && ctx.Err() == nil {
		var previewErr error
		if query.previewReady != nil {
			previewErr = query.previewReady()
			result.err = errors.Join(result.err, previewErr)
		}
		// Measure children first, so a large root cannot delay all size updates.
		sort.SliceStable(pendingDirectories, func(i, j int) bool {
			return pendingDirectories[i].depth > pendingDirectories[j].depth
		})
		for _, pending := range pendingDirectories {
			if ctx.Err() != nil || previewErr != nil {
				break
			}
			entry, err := directoryEntry(ctx, pending.path, directoryTarget)
			if err != nil {
				result.recordSkip(err)
				continue
			}
			emit(entry, pending.depth, pending.findPath)
		}
	}
	if ctx.Err() != nil {
		result.err = ctx.Err()
	}
	if includeDirectories && !query.deferCollapse && consume == nil {
		return collapseDirectoryEntries(result)
	}
	return result
}

func (q findQuery) followsLink(path, root string) bool {
	mode := 'P'
	for _, flag := range q.flags {
		for _, value := range strings.TrimPrefix(flag, "-") {
			if strings.ContainsRune("HLP", value) {
				mode = value
			}
		}
	}
	absolute, _ := filepath.Abs(root)
	return mode == 'L' || mode == 'H' && path == absolute
}
