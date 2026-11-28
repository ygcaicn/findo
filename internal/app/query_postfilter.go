package app

import (
	"fmt"
	"strings"
)

// Size is computed after candidate discovery. AND terms can be factored into
// independent list filters; OR/NOT keep their guards in the residual query.
func splitSizeFilter(node *searchNode) (*searchNode, *searchNode) {
	if !queryNeedsDirectorySize(node) {
		return node, searchGroup(searchOpen)
	}
	if node.token.mode == "size" {
		return searchGroup(searchOpen), node
	}
	if node.kind == searchOpen {
		var candidates, filters []*searchNode
		for _, child := range node.children {
			candidate, filter := splitSizeFilter(child)
			candidates = append(candidates, candidate)
			filters = append(filters, filter)
		}
		return simplifyFilter(searchOpen, candidates...), simplifyFilter(searchOpen, filters...)
	}
	return sizeCandidates(node), node
}

func sizeCandidates(node *searchNode) *searchNode {
	if !queryNeedsDirectorySize(node) {
		return node
	}
	if node.token.mode == "size" || node.kind == searchNot {
		return searchGroup(searchOpen)
	}
	var children []*searchNode
	for _, child := range node.children {
		children = append(children, sizeCandidates(child))
	}
	return simplifyFilter(node.kind, children...)
}

func filterConstant(node *searchNode) (bool, bool) {
	if node == nil || node.kind == searchOpen && len(node.children) == 0 {
		return true, true
	}
	return false, node.kind == searchOr && len(node.children) == 0
}

func simplifyFilter(kind searchTokenKind, children ...*searchNode) *searchNode {
	var kept []*searchNode
	for _, child := range children {
		if value, constant := filterConstant(child); constant {
			if kind == searchOpen && !value || kind == searchOr && value {
				return child
			}
			continue
		}
		kept = append(kept, child)
	}
	return searchGroup(kind, kept...)
}

// Native atoms are kept verbatim in the candidate find command. Only atoms
// needed by a residual OR/NOT are translated into the list query language.
type findFilterNode struct {
	kind     searchTokenKind
	args     []string
	children []*findFilterNode
}

func deferNativeSizes(query findQuery) (findQuery, string, error) {
	if !containsString(query.expression, "-size") {
		return query, "", nil
	}
	position := 0
	var traversal []string
	var parseOr, parseAnd, parseTerm func() (*findFilterNode, error)
	parseTerm = func() (*findFilterNode, error) {
		if position >= len(query.expression) {
			return nil, fmt.Errorf("%s", tr("find 表达式缺少条件"))
		}
		arg := query.expression[position]
		position++
		if arg == "!" || arg == "-not" {
			child, err := parseTerm()
			return &findFilterNode{kind: searchNot, children: []*findFilterNode{child}}, err
		}
		if arg == "(" {
			node, err := parseOr()
			if err != nil {
				return nil, err
			}
			if position >= len(query.expression) || query.expression[position] != ")" {
				return nil, fmt.Errorf("%s", tr("左括号缺少对应的右括号"))
			}
			position++
			return node, nil
		}
		args := []string{arg}
		if findNeedsValue(arg) || arg == "-depth" && position < len(query.expression) && findNumber(query.expression[position]) {
			if position >= len(query.expression) {
				return nil, fmt.Errorf(tr("%s 需要一个参数"), arg)
			}
			args = append(args, query.expression[position])
			position++
		}
		if arg == "-maxdepth" || arg == "-mindepth" {
			traversal = append(traversal, args...)
			return &findFilterNode{kind: searchOpen}, nil
		}
		return &findFilterNode{kind: searchTerm, args: args}, nil
	}
	parseAnd = func() (*findFilterNode, error) {
		first, err := parseTerm()
		if err != nil {
			return nil, err
		}
		children := []*findFilterNode{first}
		for position < len(query.expression) && query.expression[position] != ")" && query.expression[position] != "-o" && query.expression[position] != "-or" {
			if query.expression[position] == "-a" || query.expression[position] == "-and" {
				position++
			}
			next, err := parseTerm()
			if err != nil {
				return nil, err
			}
			children = append(children, next)
		}
		return &findFilterNode{kind: searchOpen, children: children}, nil
	}
	parseOr = func() (*findFilterNode, error) {
		first, err := parseAnd()
		if err != nil {
			return nil, err
		}
		children := []*findFilterNode{first}
		for position < len(query.expression) && (query.expression[position] == "-o" || query.expression[position] == "-or") {
			position++
			next, err := parseAnd()
			if err != nil {
				return nil, err
			}
			children = append(children, next)
		}
		return &findFilterNode{kind: searchOr, children: children}, nil
	}
	root, err := parseOr()
	if err != nil {
		return query, "", err
	}
	if position != len(query.expression) {
		return query, "", fmt.Errorf("%s", tr("多余的右括号"))
	}

	// Reuse the Boolean factoring implementation, carrying native atoms in a
	// side map so candidate serialization never changes their find semantics.
	atoms := map[*searchNode][]string{}
	var convert func(*findFilterNode) (*searchNode, error)
	convert = func(node *findFilterNode) (*searchNode, error) {
		if node.kind == searchTerm {
			if node.args[0] == "-true" {
				return searchGroup(searchOpen), nil
			}
			if node.args[0] == "-false" {
				return searchGroup(searchOr), nil
			}
			if node.args[0] == "-size" {
				match, err := compileSearchSize(node.args[1])
				return &searchNode{kind: searchTerm, token: searchToken{mode: "size", value: node.args[1]}, match: match}, err
			}
			leaf := &searchNode{kind: searchTerm}
			atoms[leaf] = node.args
			return leaf, nil
		}
		var children []*searchNode
		for _, child := range node.children {
			converted, err := convert(child)
			if err != nil {
				return nil, err
			}
			children = append(children, converted)
		}
		if node.kind == searchNot {
			return &searchNode{kind: searchNot, children: children}, nil
		}
		return simplifyFilter(node.kind, children...), nil
	}
	node, err := convert(root)
	if err != nil {
		return query, "", err
	}
	candidate, filter := splitSizeFilter(node)
	var nativeArgs func(*searchNode) []string
	nativeArgs = func(node *searchNode) []string {
		if value, constant := filterConstant(node); constant {
			if value {
				return []string{"-true"}
			}
			return []string{"-false"}
		}
		if args, ok := atoms[node]; ok {
			return args
		}
		if node.kind == searchNot {
			return append(append([]string{"!", "("}, nativeArgs(node.children[0])...), ")")
		}
		args := []string{"("}
		for index, child := range node.children {
			if index > 0 {
				if node.kind == searchOr {
					args = append(args, "-o")
				} else {
					args = append(args, "-a")
				}
			}
			args = append(args, nativeArgs(child)...)
		}
		return append(args, ")")
	}
	post, err := formatFilterQuery(filter, atoms)
	if err != nil {
		return query, "", err
	}
	query.expression = nativeArgs(candidate)
	query.expression = append(query.expression, traversal...)
	return query, post, nil
}

func formatFilterQuery(node *searchNode, native map[*searchNode][]string) (string, error) {
	if value, constant := filterConstant(node); constant {
		if value {
			return "", nil
		}
		return "(type:f type:d)", nil
	}
	if node.kind == searchNot {
		child, err := formatFilterQuery(node.children[0], native)
		if child == "" {
			return "(type:f type:d)", err
		}
		return "!(" + child + ")", err
	}
	if node.kind == searchOpen || node.kind == searchOr {
		var parts []string
		for _, child := range node.children {
			part, err := formatFilterQuery(child, native)
			if err != nil {
				return "", err
			}
			if part != "" {
				parts = append(parts, "("+part+")")
			}
		}
		separator := " "
		if node.kind == searchOr {
			separator = " or "
		}
		return strings.Join(parts, separator), nil
	}
	mode, value := node.token.mode, node.token.value
	if args, ok := native[node]; ok {
		if len(args) != 2 {
			return "", fmt.Errorf(tr("无法将 %s 转为列表过滤；请先查询，再在 / 输入 size: 条件"), args[0])
		}
		mode, value = strings.TrimPrefix(args[0], "-"), args[1]
		mode = strings.ToLower(mode)
		if mode == "t" {
			mode = "type"
		}
		if _, ok := searchPrefixes[mode]; !ok {
			return "", fmt.Errorf(tr("无法将 %s 转为列表过滤；请先查询，再在 / 输入 size: 条件"), args[0])
		}
	}
	quoted := value
	if mode == "" {
		return "\"" + strings.ReplaceAll(strings.ReplaceAll(value, "\\", "\\\\"), "\"", "\\\"") + "\"", nil
	}
	if mode == "" || strings.ContainsAny(value, " \t\n\r()'\"") {
		if !strings.Contains(value, "'") && !strings.HasSuffix(value, "\\") {
			quoted = "'" + value + "'"
		} else {
			quoted = "\"" + strings.ReplaceAll(value, "\"", "\\\"") + "\""
		}
	}
	if mode == "" {
		return quoted, nil
	}
	return mode + ":" + quoted, nil
}
