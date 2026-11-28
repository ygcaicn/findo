package app

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

type searchEntry struct {
	full, folded string
	findPath     string
	depth        int // Relative to the current scan root; -1 when unavailable.
	file         fileEntry
	now          time.Time
	ruleMemo     *ruleMemo
}
type searchMatcher func(searchEntry) bool

type listSearch struct {
	roots      []scanTarget
	contextual bool
	match      searchMatcher
	fold       bool
	node       *searchNode
	rules      bool
}

func (query listSearch) matches(entry fileEntry) bool {
	return query.matchesAt(entry, time.Now())
}

func (query listSearch) matchesAt(entry fileEntry, now time.Time) bool {
	if query.match == nil {
		return true
	}
	if entry.size < 0 && queryNeedsDirectorySize(query.node) {
		return false
	}
	path := searchEntry{full: entry.path, file: entry, now: now, depth: -1}
	if query.rules {
		path.ruleMemo = &ruleMemo{}
	}
	if query.fold {
		path.folded = entry.foldedPath
		if path.folded == "" {
			path.folded = strings.ToLower(path.full)
		}
	}
	if query.contextual {
		for _, root := range query.roots {
			if !pathWithinDirectory(entry.path, root.root) {
				continue
			}
			path.depth = relativeScanDepth(root.root, entry.path)
			path.findPath = queryFindPath(entry.path, root.root, root.findRoot)
			if query.match(path) {
				return true
			}
		}
		if path.depth >= 0 {
			return false
		}
	}
	return query.match(path)
}

type searchTokenKind uint8

const (
	searchEnd searchTokenKind = iota
	searchTerm
	searchOr
	searchNot
	searchOpen
	searchClose
)

type searchToken struct {
	kind  searchTokenKind
	pos   int // One-based rune position in the query.
	mode  string
	value string
}

func searchErrorAt(pos int, message string) error {
	return fmt.Errorf(tr("第 %d 字符：%s"), pos, message)
}

// Pattern escapes are preserved for regexp/glob compilation. Parentheses in an
// unquoted regex belong to that pattern while its own groups are still open.
func tokenizeListSearch(query string) ([]searchToken, error) {
	runes := []rune(query)
	if len(runes) > 8192 {
		return nil, searchErrorAt(8193, tr("表达式过长（最多 8192 字符）"))
	}
	var tokens []searchToken
	for index := 0; index < len(runes); {
		if unicode.IsSpace(runes[index]) {
			index++
			continue
		}
		if len(tokens) >= 512 {
			return nil, searchErrorAt(index+1, tr("表达式过于复杂（最多 512 个词或运算符）"))
		}
		token := searchToken{pos: index + 1}
		switch runes[index] {
		case '!':
			token.kind = searchNot
		case '(':
			token.kind = searchOpen
		case ')':
			token.kind = searchClose
		}
		if token.kind != searchEnd {
			tokens = append(tokens, token)
			index++
			continue
		}
		token.kind = searchTerm
		for end := index; end < len(runes) && unicode.IsLetter(runes[end]); end++ {
			if end+1 < len(runes) && runes[end+1] == ':' {
				prefix := strings.ToLower(string(runes[index : end+1]))
				if _, ok := searchPrefixes[prefix]; ok {
					token.mode, index = prefix, end+2
				} else if suggested := suggestSearchPrefix(prefix); suggested != "" {
					return nil, searchErrorAt(token.pos, fmt.Sprintf(tr("未知搜索前缀 %s:；请使用 %s:（按字面搜索请加引号）"), prefix, suggested))
				}
				break
			}
		}
		patternMode := searchPrefixes[token.mode].pattern
		regexMode := token.mode == "re" || token.mode == "regex"
		valueStart := index
		var value strings.Builder
		var quote rune
		var quotePos int
		literal, regexDepth := false, 0
		for index < len(runes) {
			character := runes[index]
			if character == '\\' {
				if index+1 == len(runes) {
					return nil, searchErrorAt(index+1, tr("反斜杠后缺少字符"))
				}
				next := runes[index+1]
				if patternMode && (quote == 0 || next != quote) {
					value.WriteRune(character)
				}
				value.WriteRune(next)
				literal = true
				index += 2
				continue
			}
			if quote != 0 {
				if character == quote {
					quote = 0
				} else {
					value.WriteRune(character)
				}
				index++
				continue
			}
			if index == valueStart && (character == '\'' || character == '"') {
				quote, quotePos, literal = character, index+1, true
				index++
				continue
			}
			if unicode.IsSpace(character) {
				break
			}
			if character == '[' && patternMode {
				end := searchClassEnd(runes, index, regexMode)
				value.WriteString(string(runes[index:end]))
				index = end
				continue
			}
			if character == '(' {
				if !regexMode {
					break
				}
				regexDepth++
			}
			if character == ')' {
				if !regexMode || regexDepth == 0 {
					break
				}
				regexDepth--
			}
			value.WriteRune(character)
			index++
		}
		if quote != 0 {
			return nil, searchErrorAt(quotePos, tr("引号未闭合"))
		}
		token.value = value.String()
		if token.value == "" {
			return nil, searchErrorAt(token.pos, tr("匹配内容不能为空"))
		}
		if token.mode == "" && !literal && strings.EqualFold(token.value, "or") {
			token.kind = searchOr
		}
		tokens = append(tokens, token)
	}
	return append(tokens, searchToken{kind: searchEnd, pos: len(runes) + 1}), nil
}

// Keep spaces and parentheses inside character classes out of the expression
// grammar, including a leading literal ] and POSIX classes in Go regexes.
func searchClassEnd(runes []rune, start int, regex bool) int {
	index := start + 1
	if regex && index < len(runes) && runes[index] == '^' {
		index++
	}
	if regex && index < len(runes) && runes[index] == ']' {
		index++
	}
	for index < len(runes) {
		if runes[index] == '\\' {
			index = min(index+2, len(runes))
			continue
		}
		if regex && runes[index] == '[' && index+1 < len(runes) && runes[index+1] == ':' {
			index += 2
			for index+1 < len(runes) && !(runes[index] == ':' && runes[index+1] == ']') {
				index++
			}
			index = min(index+2, len(runes))
			continue
		}
		if runes[index] == ']' {
			return index + 1
		}
		index++
	}
	return index
}

type searchNode struct {
	sourceType bool
	kind       searchTokenKind
	token      searchToken
	children   []*searchNode
	match      searchMatcher
	binding    *ruleBinding
}

func (node *searchNode) matches(entry searchEntry) bool {
	if node == nil {
		return true
	}
	switch node.kind {
	case searchNot:
		return !node.children[0].matches(entry)
	case searchOpen:
		for _, child := range node.children {
			if !child.matches(entry) {
				return false
			}
		}
		return true
	case searchOr:
		for _, child := range node.children {
			if child.matches(entry) {
				return true
			}
		}
		return false
	default:
		return node.match(entry)
	}
}

func searchGroup(kind searchTokenKind, children ...*searchNode) *searchNode {
	if len(children) == 1 {
		return children[0]
	}
	return &searchNode{kind: kind, children: children}
}

type listSearchParser struct {
	tokens  []searchToken
	index   int
	fold    bool
	rules   bool
	catalog *ruleCatalog
	startup bool
}

func parseListSearch(query string) (listSearch, error) {
	catalog, err := builtinRuleCatalog()
	if err != nil {
		return listSearch{}, err
	}
	return parseListSearchWithRules(query, catalog)
}

func parseListSearchWithRules(query string, catalog *ruleCatalog) (listSearch, error) {
	return parseSearchWithRules(query, catalog, false)
}

func parseSearchWithRules(query string, catalog *ruleCatalog, startup bool) (listSearch, error) {
	tokens, err := tokenizeListSearch(query)
	if err != nil {
		return listSearch{}, err
	}
	parser := listSearchParser{tokens: tokens, catalog: catalog, startup: startup}
	if parser.current().kind == searchEnd {
		return listSearch{}, nil
	}
	node, err := parser.parseOr(0)
	if err == nil && parser.current().kind != searchEnd {
		err = searchErrorAt(parser.current().pos, tr("多余的右括号"))
	}
	if err != nil {
		return listSearch{}, err
	}
	return listSearch{match: node.matches, fold: parser.fold, node: node, rules: parser.rules, contextual: queryHasDepth(node) || queryUsesFindPaths(node)}, nil
}

func (parser *listSearchParser) current() searchToken { return parser.tokens[parser.index] }

func (parser *listSearchParser) parseOr(depth int) (*searchNode, error) {
	first, err := parser.parseAnd(depth)
	if err != nil {
		return nil, err
	}
	terms := []*searchNode{first}
	for parser.current().kind == searchOr {
		parser.index++
		next, err := parser.parseAnd(depth)
		if err != nil {
			return nil, err
		}
		terms = append(terms, next)
	}
	return searchGroup(searchOr, terms...), nil
}

func (parser *listSearchParser) parseAnd(depth int) (*searchNode, error) {
	first, err := parser.parseUnary(depth)
	if err != nil {
		return nil, err
	}
	terms := []*searchNode{first}
	for kind := parser.current().kind; kind == searchTerm || kind == searchNot || kind == searchOpen; kind = parser.current().kind {
		next, err := parser.parseUnary(depth)
		if err != nil {
			return nil, err
		}
		terms = append(terms, next)
	}
	return searchGroup(searchOpen, terms...), nil
}

func (parser *listSearchParser) parseUnary(depth int) (*searchNode, error) {
	token := parser.current()
	if depth > 64 {
		return nil, searchErrorAt(token.pos, tr("分组或否定嵌套过深（最多 64 层）"))
	}
	switch token.kind {
	case searchNot:
		parser.index++
		term, err := parser.parseUnary(depth + 1)
		if err != nil {
			return nil, err
		}
		return &searchNode{kind: searchNot, children: []*searchNode{term}}, nil
	case searchOpen:
		parser.index++
		term, err := parser.parseOr(depth + 1)
		if err != nil {
			return nil, err
		}
		if parser.current().kind != searchClose {
			return nil, searchErrorAt(parser.current().pos, tr("左括号缺少对应的右括号"))
		}
		parser.index++
		return term, nil
	case searchTerm:
		parser.index++
		if (token.mode == "maxdepth" || token.mode == "mindepth") && !parser.startup {
			return nil, searchErrorAt(token.pos, fmt.Sprintf(tr("%s: 仅用于启动查询；列表搜索不能改变扫描深度"), token.mode))
		}
		if token.mode == "lable" {
			token.mode = "label"
		}
		node := &searchNode{kind: searchTerm, token: token}
		if token.mode == "" {
			parser.fold = true
			value := strings.ToLower(token.value)
			node.match = func(entry searchEntry) bool { return strings.Contains(entry.folded, value) }
			return node, nil
		}
		if token.mode == "rule" {
			parser.rules = true
			name := parser.catalog.canonical(token.value)
			if name == "" {
				if choices := parser.catalog.ambiguous[strings.ToLower(token.value)]; len(choices) > 0 {
					return nil, searchErrorAt(token.pos, "Ambiguous rule "+token.value+"; use rule:"+strings.Join(choices, " or rule:"))
				}
				return nil, searchErrorAt(token.pos, tr("未知规则 ")+token.value+tr("；findo rule list 查看规则"))
			}
			node.token.value = name
			parser.fold = true
			node.match = func(entry searchEntry) bool { return parser.catalog.matches(name, entry) }
			return node, nil
		}
		match, err := searchPrefixes[token.mode].compile(token.value)
		if err != nil {
			return nil, searchErrorAt(token.pos, token.mode+tr(" 条件无效：")+err.Error())
		}
		node.match = match
		return node, nil
	default:
		return nil, searchErrorAt(token.pos, tr("此处需要匹配词、! 或左括号"))
	}
}

// Unlike filepath.Match, wildcards here span directory separators. Anchor the
// pattern to the entire path; regex terms instead keep their own anchor rules.
func compileListGlob(pattern string) (*regexp.Regexp, error) {
	return compileListGlobCase(pattern, true)
}

func compileListGlobCase(pattern string, insensitive bool) (*regexp.Regexp, error) {
	runes := []rune(pattern)
	var result strings.Builder
	if insensitive {
		result.WriteString(`(?is)\A`)
	} else {
		result.WriteString(`(?s)\A`)
	}
	for index := 0; index < len(runes); index++ {
		switch character := runes[index]; character {
		case '*':
			result.WriteString(".*")
		case '?':
			result.WriteByte('.')
		case '\\':
			index++
			if index == len(runes) {
				return nil, fmt.Errorf("%s", tr("反斜杠后缺少字符"))
			}
			result.WriteString(regexp.QuoteMeta(string(runes[index])))
		case '[':
			result.WriteByte('[')
			index++
			if index < len(runes) && (runes[index] == '!' || runes[index] == '^') {
				result.WriteByte('^')
				index++
			}
			start := index
			for index < len(runes) && runes[index] != ']' {
				character = runes[index]
				if character == '\\' {
					index++
					if index == len(runes) {
						return nil, fmt.Errorf("%s", tr("字符组中的转义未完成"))
					}
					character = runes[index]
					if character == '-' {
						result.WriteByte('\\')
					}
				}
				if strings.ContainsRune(`\]^[]`, character) {
					result.WriteByte('\\')
				}
				result.WriteRune(character)
				index++
			}
			if index == len(runes) || index == start {
				return nil, fmt.Errorf("%s", tr("字符组为空或未闭合"))
			}
			result.WriteByte(']')
		default:
			result.WriteString(regexp.QuoteMeta(string(character)))
		}
	}
	result.WriteString(`\z`)
	return regexp.Compile(result.String())
}

// Catch close misspellings without treating URLs or ordinary colon-containing
// names as query operators. Quoted terms always remain literal text.
func suggestSearchPrefix(prefix string) string {
	keys := make([]string, 0, len(searchPrefixes))
	for key := range searchPrefixes {
		if onePrefixEdit(prefix, key) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	if len(keys) == 1 {
		return keys[0]
	}
	return ""
}
func onePrefixEdit(a, b string) bool {
	left, right := []rune(a), []rune(b)
	if len(left) == len(right) {
		var positions []int
		for i := range left {
			if left[i] != right[i] {
				positions = append(positions, i)
				if len(positions) > 2 {
					return false
				}
			}
		}
		if len(positions) <= 1 {
			return true
		}
		i, j := positions[0], positions[1]
		return j == i+1 && left[i] == right[j] && left[j] == right[i]
	}
	if len(left) < len(right) {
		left, right = right, left
	}
	if len(left) != len(right)+1 {
		return false
	}
	i, j := 0, 0
	for i < len(left) && j < len(right) {
		if left[i] == right[j] {
			i++
			j++
		} else {
			i++
			if i-j > 1 {
				return false
			}
		}
	}
	return true
}
