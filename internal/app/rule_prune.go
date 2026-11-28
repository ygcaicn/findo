package app

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

// Prune is traversal policy, separate from the result predicate. It never
// implicitly excludes the matching directory itself from query results.
func parseRootPrune(expression string) (*searchNode, error) {
	if expression == "" {
		return nil, nil
	}
	query, err := parseListSearchWithRules(expression, &ruleCatalog{})
	if err != nil {
		return nil, err
	}
	var validate func(*searchNode) error
	validate = func(node *searchNode) error {
		if node == nil {
			return fmt.Errorf("roots.prune needs a condition")
		}
		if node.kind == searchTerm {
			switch node.token.mode {
			case "type", "path", "ipath", "name", "iname", "match", "imath":
			default:
				return fmt.Errorf("roots.prune only supports type/path/name conditions and boolean operators")
			}
		}
		for _, child := range node.children {
			if err := validate(child); err != nil {
				return err
			}
		}
		return nil
	}
	return query.node, validate(query.node)
}

func (target scanTarget) prunesDirectory(path string) bool {
	if target.prune == nil {
		return false
	}
	file := fileEntry{path: path, name: filepath.Base(path), foldedPath: strings.ToLower(path), foldedName: strings.ToLower(filepath.Base(path)), info: rootPruneDirectory{}}
	return target.prune.matches(searchEntry{full: path, file: file, findPath: queryFindPath(path, target.root, target.findRoot)})
}

// Check only ancestors: find -prune still visits its matching directory.
func (target scanTarget) prunesPath(path string) bool {
	if target.prune == nil || path == target.root {
		return false
	}
	for parent := filepath.Dir(path); pathWithinDirectory(parent, target.root); parent = filepath.Dir(parent) {
		if target.prunesDirectory(parent) {
			return true
		}
		if parent == target.root || parent == filepath.Dir(parent) {
			break
		}
	}
	return false
}

type rootPruneDirectory struct{}

func (rootPruneDirectory) Name() string       { return "" }
func (rootPruneDirectory) Size() int64        { return 0 }
func (rootPruneDirectory) Mode() fs.FileMode  { return fs.ModeDir }
func (rootPruneDirectory) ModTime() time.Time { return time.Time{} }
func (rootPruneDirectory) IsDir() bool        { return true }
func (rootPruneDirectory) Sys() any           { return nil }
