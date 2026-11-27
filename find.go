package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type findQuery struct {
	flags      []string
	expression []string
}

func (q findQuery) active() bool { return len(q.flags)+len(q.expression) > 0 }

// Accept query/traversal predicates only. Values are consumed before looking
// for any other options, so a pattern such as "--exclude" stays literal.
var findValuePredicates = map[string]bool{
	"-amin": true, "-atime": true, "-anewer": true,
	"-Bmin": true, "-Btime": true, "-Bnewer": true,
	"-cmin": true, "-ctime": true, "-cnewer": true,
	"-mmin": true, "-mtime": true, "-mnewer": true, "-newer": true,
	"-name": true, "-iname": true, "-path": true, "-ipath": true,
	"-wholename": true, "-iwholename": true, "-regex": true, "-iregex": true,
	"-lname": true, "-ilname": true, "-type": true, "-size": true,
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
				return nil, query, fmt.Errorf("%s 需要一个参数", arg)
			}
			i++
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
			return nil, query, fmt.Errorf("不支持 find 动作 %s；查询结果在 TUI 中操作，Backspace 移入废纸篓", arg)
		}
		if !nativeOnly {
			name, _, hasValue := strings.Cut(arg, "=")
			if name == "--include" || name == "--exclude" || name == "--type" || name == "-t" || name == "-x" {
				app = append(app, arg)
				if !hasValue {
					if i+1 >= len(args) {
						return nil, query, fmt.Errorf("%s 需要一个参数", arg)
					}
					i++
					app = append(app, args[i])
				}
				continue
			}
			if arg == "--help" || arg == "-h" || arg == "--version" || arg == "-v" ||
				strings.HasPrefix(arg, "-t") || strings.HasPrefix(arg, "-x") {
				app = append(app, arg)
				continue
			}
		}
		if strings.HasPrefix(arg, "-") {
			return nil, query, fmt.Errorf("不支持参数 %q；可使用系统 find 的查询参数，如 -name、-type、-size、-mtime", arg)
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
		args = append(args, "-f", root)
	} else {
		args = append(args, root)
	}
	if len(q.expression) > 0 {
		args = append(args, "(")
		args = append(args, q.expression...)
		args = append(args, ")")
	}
	// Group first so -or cannot bypass the output action or regular-file test.
	return append(args, "-type", "f", "-print0")
}

type findErrorOutput struct{ data []byte }

func (output *findErrorOutput) Write(data []byte) (int, error) {
	const limit = 16384
	output.data = append(output.data, data[:min(len(data), limit-len(output.data))]...)
	return len(data), nil
}

func scanWithFind(ctx context.Context, root string, query findQuery, filter fileFilter) scanResult {
	var result scanResult
	if err := ctx.Err(); err != nil {
		result.err = err
		return result
	}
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
	reader := bufio.NewReader(stdout)
	for {
		path, readErr := reader.ReadString(0)
		if readErr != nil {
			if readErr != io.EOF {
				result.err = readErr
			}
			break
		}
		path = strings.TrimSuffix(path, "\x00")
		if !filter.matches(filepath.Base(path)) {
			continue
		}
		path, err = filepath.Abs(path)
		if err != nil {
			result.recordSkip(err)
			continue
		}
		info, err := os.Lstat(path)
		if err != nil {
			result.recordSkip(err)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		result.files = append(result.files, fileEntry{path: path, name: info.Name(), size: info.Size(), modified: info.ModTime(), info: info})
		result.bytes += info.Size()
	}
	if err := command.Wait(); err != nil {
		result.err = fmt.Errorf("find 查询未完成：%w", commandError(err, stderr.data))
	}
	if ctx.Err() != nil {
		result.err = ctx.Err()
	}
	return result
}
