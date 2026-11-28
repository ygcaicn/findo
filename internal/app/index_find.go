package app

import (
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type indexedFindEntry struct {
	file  fileEntry
	path  string
	node  *directoryNode
	depth int
	prune bool
	now   time.Time
}
type indexedFindPredicate func(*indexedFindEntry) bool
type indexedFind struct {
	predicate        indexedFindPredicate
	minimum, maximum int
}

// The common metadata predicates run entirely against the unfiltered index.
// Other native predicates retain their system-find implementation.
func compileIndexedFind(query findQuery) (indexedFind, bool) {
	result := indexedFind{maximum: -1}
	for _, flag := range query.flags {
		if strings.ContainsAny(flag, "LHXd") {
			return result, false
		}
	}
	position, supported := 0, true
	var parseOr, parseAnd, parseTerm func() indexedFindPredicate
	parseTerm = func() indexedFindPredicate {
		if position >= len(query.expression) {
			supported = false
			return func(*indexedFindEntry) bool { return false }
		}
		token := query.expression[position]
		position++
		if token == "!" || token == "-not" {
			child := parseTerm()
			return func(entry *indexedFindEntry) bool { return !child(entry) }
		}
		if token == "(" {
			child := parseOr()
			if position >= len(query.expression) || query.expression[position] != ")" {
				supported = false
			} else {
				position++
			}
			return child
		}
		value := ""
		if findNeedsValue(token) {
			if position >= len(query.expression) {
				supported = false
			} else {
				value = query.expression[position]
				position++
			}
		}
		switch token {
		case "-true":
			return func(*indexedFindEntry) bool { return true }
		case "-false":
			return func(*indexedFindEntry) bool { return false }
		case "-prune":
			return func(entry *indexedFindEntry) bool { entry.prune = true; return true }
		case "-maxdepth", "-mindepth":
			depth, err := strconv.Atoi(value)
			if err != nil || depth < 0 {
				supported = false
			}
			if token == "-maxdepth" {
				result.maximum = depth
			} else {
				result.minimum = depth
			}
			return func(*indexedFindEntry) bool { return true }
		case "-name", "-iname", "-path", "-ipath", "-wholename", "-iwholename":
			insensitive := strings.HasPrefix(token, "-i")
			pattern := strings.ReplaceAll(value, "/", "\x00")
			if insensitive {
				pattern = strings.ToLower(pattern)
			}
			if _, err := filepath.Match(pattern, ""); err != nil {
				supported = false
			}
			return func(entry *indexedFindEntry) bool {
				candidate := entry.path
				if token == "-name" || token == "-iname" {
					candidate = entry.file.name
				}
				candidate = strings.ReplaceAll(candidate, "/", "\x00")
				if insensitive {
					candidate = strings.ToLower(candidate)
				}
				match, _ := filepath.Match(pattern, candidate)
				return match
			}
		case "-type":
			if len(value) != 1 || !strings.Contains("fdlbcpDs", value) {
				supported = false
			}
			return func(entry *indexedFindEntry) bool {
				switch value {
				case "f":
					return entry.node.info.Mode().IsRegular()
				case "d":
					return entry.node.info.IsDir()
				case "l":
					return entry.node.info.Mode()&fs.ModeSymlink != 0
				}
				return false
			}
		case "-size":
			matcher, err := compileSearchSize(value)
			if err != nil {
				supported = false
				return func(*indexedFindEntry) bool { return false }
			}
			return func(entry *indexedFindEntry) bool { return matcher(searchEntry{file: entry.file, now: entry.now}) }
		case "-mtime", "-mmin", "-atime", "-amin", "-ctime", "-cmin", "-Btime", "-Bmin":
			field := token[1]
			if field == 'B' {
				field = 'b'
			}
			matcher, err := searchTimeCompiler(field, strings.HasSuffix(token, "min"))(value)
			if err != nil {
				supported = false
				return func(*indexedFindEntry) bool { return false }
			}
			return func(entry *indexedFindEntry) bool { return matcher(searchEntry{file: entry.file, now: entry.now}) }
		case "-empty":
			return func(entry *indexedFindEntry) bool {
				return entry.node.info.IsDir() && len(entry.node.children) == 0 || entry.node.info.Mode().IsRegular() && entry.node.info.Size() == 0
			}
		default:
			supported = false
			return func(*indexedFindEntry) bool { return false }
		}
	}
	parseAnd = func() indexedFindPredicate {
		left := parseTerm()
		for position < len(query.expression) && query.expression[position] != ")" && query.expression[position] != "-o" && query.expression[position] != "-or" {
			if query.expression[position] == "-a" || query.expression[position] == "-and" {
				position++
			}
			right, previous := parseTerm(), left
			left = func(entry *indexedFindEntry) bool { return previous(entry) && right(entry) }
		}
		return left
	}
	parseOr = func() indexedFindPredicate {
		left := parseAnd()
		for position < len(query.expression) && (query.expression[position] == "-o" || query.expression[position] == "-or") {
			position++
			right, previous := parseAnd(), left
			left = func(entry *indexedFindEntry) bool { return previous(entry) || right(entry) }
		}
		return left
	}
	if len(query.expression) == 0 {
		result.predicate = func(*indexedFindEntry) bool { return true }
	} else {
		result.predicate = parseOr()
	}
	return result, supported && position == len(query.expression)
}
