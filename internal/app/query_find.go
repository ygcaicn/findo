package app

import (
	"runtime"
	"strconv"
	"strings"
)

type queryFindContext struct {
	root       string
	basicRegex bool
}

// Return a necessary native condition and whether it is also sufficient.
// A negation is pushed only when its child is exact; otherwise a native NOT
// could exclude entries that the supplementary matcher would have accepted.
func compileQueryFind(node *searchNode, directories, absolutePaths bool, catalog *ruleCatalog, scopes ...queryFindContext) ([]string, bool) {
	if node == nil {
		return []string{"-true"}, true
	}
	switch node.kind {
	case searchNot:
		args, exact := compileQueryFind(node.children[0], directories, absolutePaths, catalog, scopes...)
		if !exact {
			return []string{"-true"}, false
		}
		return append(append([]string{"!", "("}, args...), ")"), true
	case searchOpen, searchOr:
		operator := "-a"
		if node.kind == searchOr {
			operator = "-o"
		}
		args := []string{"("}
		exact := true
		for index, child := range node.children {
			if index > 0 {
				args = append(args, operator)
			}
			part, partExact := compileQueryFind(child, directories, absolutePaths, catalog, scopes...)
			args = append(args, part...)
			exact = exact && partExact
		}
		if len(node.children) == 0 {
			if node.kind == searchOr {
				return []string{"-false"}, true
			}
			return []string{"-true"}, true
		}
		return append(args, ")"), exact
	}
	token := node.token
	switch token.mode {
	case "":
		if !absolutePaths {
			return []string{"-true"}, false
		}
		return []string{"-ipath", "*" + escapeFindGlob(token.value) + "*"}, true
	case "match", "imath":
		flag := "-ipath"
		if token.mode == "match" {
			flag = "-path"
		}
		return []string{flag, token.value}, true
	case "ipath", "path":
		return []string{"-" + token.mode, token.value}, true
	case "regex":
		if len(scopes) > 0 && scopes[0].basicRegex {
			return []string{"-regex", token.value}, true
		}
		return []string{"-true"}, false
	case "name", "iname":
		return []string{"-" + token.mode, token.value}, true
	case "maxdepth", "mindepth":
		depth, _ := strconv.Atoi(token.value)
		if token.mode == "mindepth" && depth == 0 {
			return []string{"-true"}, true
		}
		if len(scopes) == 0 || depth > 256 {
			return []string{"-true"}, false
		}
		// find's -path wildcards span separators. N literal separators test
		// depth >= N without invoking the global -maxdepth inside an OR branch.
		root := escapeFindGlob(scopes[0].root)
		base := escapeFindGlob(strings.TrimRight(scopes[0].root, "/"))
		if token.mode == "maxdepth" {
			pattern := base + strings.Repeat("/*", depth+1)
			return []string{"(", "-path", root, "-o", "!", "-path", pattern, ")"}, true
		}
		pattern := base + strings.Repeat("/*", depth)
		return []string{"(", "!", "-path", root, "-a", "-path", pattern, ")"}, true
	case "label", "lable":
		return []string{"-true"}, false
	case "re":
		return []string{"-true"}, false
	case "rule":
		if node.binding == nil {
			return []string{"-true"}, false
		}
		binding := node.binding
		if binding.guard {
			if binding.guardKind == "file" && !directories {
				return []string{"-true"}, binding.skipRoot
			}
			kind := "f"
			if binding.guardKind == "directory" {
				kind = "d"
			}
			return []string{"-type", kind}, binding.skipRoot
		}
		if binding.rule.Entry == "directory" {
			args := []string{"-type", "d"}
			if binding.rule.Scope == "project" {
				args = append(args, "-a", "(")
				for index, name := range binding.rule.DirectoryNames {
					if index > 0 {
						args = append(args, "-o")
					}
					args = append(args, "-name", name)
				}
				args = append(args, ")")
			}
			return append(append([]string{"("}, args...), ")"), false
		}
		args := []string{"(", "("}
		if directories {
			args = []string{"(", "-type", "f", "-a", "("}
		}
		args = append(args, compileTypeFilterFind(binding.rule.filter.include)...)
		args = append(args, ")")
		if len(binding.rule.filter.exclude) > 0 {
			args = append(args, "-a", "!", "(")
			args = append(args, compileTypeFilterFind(binding.rule.filter.exclude)...)
			args = append(args, ")")
		}
		return append(args, ")"), binding.rule.Scope == "roots" && containsString(binding.rule.Paths, ".")
	case "type":
		value := strings.ToLower(token.value)
		file := value == "f"
		if !directories {
			if file {
				return []string{"-true"}, true
			}
			return []string{"-false"}, true
		}
		if file {
			return []string{"-type", "f"}, true
		}
		return []string{"-type", "d"}, true
	case "size":
		if directories {
			return []string{"-true"}, false
		}
		number, suffix, _ := parseSearchNumber(token.value)
		value := token.value
		switch suffix {
		case "b":
			value = strings.TrimSuffix(value, "b")
		case "B":
			value = strings.TrimSuffix(value, "B") + "c"
		case "K":
			value = strings.TrimSuffix(value, "K") + "k"
		case "m", "g", "t", "p":
			value = strings.TrimSuffix(value, suffix) + strings.ToUpper(suffix)
		}
		// GNU find rounds scaled sizes; byte thresholds retain the BSD
		// semantics on either platform.
		if runtime.GOOS != "darwin" && suffix != "" && suffix != "b" && suffix != "c" && suffix != "B" {
			scales := map[string]int64{"k": 1 << 10, "K": 1 << 10, "m": 1 << 20, "M": 1 << 20, "g": 1 << 30, "G": 1 << 30, "t": 1 << 40, "T": 1 << 40, "p": 1 << 50, "P": 1 << 50}
			value = formatSearchNumber(number.comparison, number.value*scales[suffix]) + "c"
		}
		return []string{"-size", value}, true
	default:
		if runtime.GOOS != "darwin" {
			return []string{"-true"}, false
		}
		prefix := token.mode
		if prefix == "btime" {
			prefix = "Btime"
		}
		if prefix == "bmin" {
			prefix = "Bmin"
		}
		return []string{"-" + prefix, token.value}, true
	}
}
func formatSearchNumber(comparison byte, value int64) string {
	prefix := ""
	if comparison != 0 {
		prefix = string(comparison)
	}
	return prefix + strconv.FormatInt(value, 10)
}
func escapeFindGlob(value string) string {
	var result strings.Builder
	for _, character := range value {
		if strings.ContainsRune("\\*?[]", character) {
			result.WriteByte('\\')
		}
		result.WriteRune(character)
	}
	return result.String()
}
func compileTypeFilterFind(filter typeFilter) []string {
	if len(filter) == 0 {
		return []string{"-true"}
	}
	var args []string
	for index, extension := range filter {
		if extension == "*" {
			return []string{"-true"}
		}
		if index > 0 {
			args = append(args, "-o")
		}
		args = append(args, "-iname", "*."+escapeFindGlob(extension))
	}
	return args
}
