package app

import (
	"path/filepath"
	"strconv"
	"strings"
)

func relativeScanDepth(root, path string) int {
	relative, err := filepath.Rel(root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return -1
	}
	if relative == "." {
		return 0
	}
	return strings.Count(relative, string(filepath.Separator)) + 1
}

func queryUsesFindPaths(node *searchNode) bool {
	if node == nil {
		return false
	}
	if node.token.mode == "path" || node.token.mode == "ipath" || node.token.mode == "match" || node.token.mode == "imath" || node.token.mode == "regex" {
		return true
	}
	for _, child := range node.children {
		if queryUsesFindPaths(child) {
			return true
		}
	}
	return false
}

func queryFindPath(path, root, spelling string) string {
	if spelling == "" || spelling == root {
		return path
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	if relative == "." {
		return spelling
	}
	return strings.TrimRight(spelling, string(filepath.Separator)) + string(filepath.Separator) + relative
}

func queryHasDepth(node *searchNode) bool {
	if node == nil {
		return false
	}
	if node.token.mode == "maxdepth" || node.token.mode == "mindepth" {
		return true
	}
	for _, child := range node.children {
		if queryHasDepth(child) {
			return true
		}
	}
	return false
}

// A necessary interval for the full Boolean query. OR takes the union's
// enclosing interval, so an unbounded file branch cannot be cut off by a
// bounded directory branch. A negative maximum means unbounded.
func queryDepthRange(node *searchNode) (int64, int64) {
	if node == nil {
		return 0, -1
	}
	if node.token.mode == "maxdepth" || node.token.mode == "mindepth" {
		depth, _ := strconv.ParseInt(node.token.value, 10, 64)
		if node.token.mode == "maxdepth" {
			return 0, depth
		}
		return depth, -1
	}
	if node.kind == searchNot {
		child := node.children[0]
		depth, _ := strconv.ParseInt(child.token.value, 10, 64)
		if child.token.mode == "maxdepth" {
			return depth + 1, -1
		}
		if child.token.mode == "mindepth" {
			if depth == 0 {
				return 1, 0 // Empty interval.
			}
			return 0, depth - 1
		}
	}
	minimum, maximum := int64(0), int64(-1)
	if node.kind == searchOpen {
		for _, child := range node.children {
			lower, upper := queryDepthRange(child)
			minimum = max(minimum, lower)
			if upper >= 0 && (maximum < 0 || upper < maximum) {
				maximum = upper
			}
		}
	} else if node.kind == searchOr {
		minimum, maximum = 1, 0
		for _, child := range node.children {
			lower, upper := queryDepthRange(child)
			if upper >= 0 && lower > upper {
				continue
			}
			if maximum >= 0 && minimum > maximum {
				minimum, maximum = lower, upper
				continue
			}
			minimum = min(minimum, lower)
			if maximum < 0 || upper < 0 {
				maximum = -1
			} else {
				maximum = max(maximum, upper)
			}
		}
	}
	return minimum, maximum
}
