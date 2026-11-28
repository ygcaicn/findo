package app

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Only measured directory results need this inventory. It stays in memory for
// the current scan session; ordinary file queries do not build a file index.
type directoryNode struct {
	info     fs.FileInfo
	children map[string]*directoryNode
	size     int64
	modified time.Time
}

func (node *directoryNode) summarize() {
	node.size, node.modified = 0, time.Time{}
	if node.info.Mode()&fs.ModeSymlink != 0 {
		return
	}
	node.modified = node.info.ModTime()
	if node.info.Mode().IsRegular() {
		node.size = node.info.Size()
	}
	for _, child := range node.children {
		node.size += child.size
		if child.modified.After(node.modified) {
			node.modified = child.modified
		}
	}
}

func readDirectoryNode(ctx context.Context, path string) (*directoryNode, error) {
	return readDirectoryNodeNamed(ctx, path, strings.Clone(filepath.Base(path)))
}

func readDirectoryNodeNamed(ctx context.Context, path, name string) (*directoryNode, error) {
	return readDirectoryNodeReusing(ctx, path, name, nil)
}

func readDirectoryNodeReusing(ctx context.Context, path, name string, measured map[string]*directoryNode) (*directoryNode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if node := measured[path]; node != nil {
		return node, nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	info = compactFileInfo(info, name)
	node := &directoryNode{info: info}
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		node.children = make(map[string]*directoryNode, len(entries))
		for _, entry := range entries {
			if ignore, ok := ctx.Value(indexIgnoreKey{}).(func(string) bool); ok && ignore(filepath.Join(path, entry.Name())) {
				continue
			}
			child, err := readDirectoryNodeReusing(ctx, filepath.Join(path, entry.Name()), entry.Name(), measured)
			if err != nil {
				return nil, err
			}
			node.children[entry.Name()] = child
		}
	}
	node.summarize()
	return node, nil
}

const (
	watchCreated = uint32(0x100)
	watchRemoved = uint32(0x200)
	watchRenamed = uint32(0x800)
	watchIsDir   = uint32(0x20000)
)

// Copy changed branches so a failed/cancelled refresh cannot corrupt the last
// successful inventory. Unchanged sibling nodes and metadata are reused.
func updateDirectoryNode(ctx context.Context, node *directoryNode, path string, parts []string, flags uint32) (*directoryNode, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if node == nil || !sameFileInfo(node.info, info) || !info.IsDir() {
		if node != nil && !info.IsDir() && unchangedIndexInfo(node.info, info) {
			return node, nil
		}
		return readDirectoryNode(ctx, path)
	}
	copy := &directoryNode{info: compactFileInfo(info, node.info.Name()), children: make(map[string]*directoryNode, len(node.children))}
	for name, child := range node.children {
		copy.children[name] = child
	}
	if len(parts) > 0 {
		name := parts[0]
		child, err := updateDirectoryNode(ctx, node.children[name], filepath.Join(path, name), parts[1:], flags)
		if err != nil {
			return nil, err
		}
		if child == nil {
			delete(copy.children, name)
		} else {
			copy.children[name] = child
		}
	} else if flags == 0 {
		// A path without FileEvents flags may describe an entire dirty subtree.
		return readDirectoryNode(ctx, path)
	} else if !node.info.ModTime().Equal(info.ModTime()) || flags&(watchCreated|watchRemoved|watchRenamed) != 0 {
		// A known directory event only needs its direct membership reconciled.
		// Changes to existing descendants arrive as their own file events.
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		copy.children = make(map[string]*directoryNode, len(entries))
		for _, entry := range entries {
			if ignore, ok := ctx.Value(indexIgnoreKey{}).(func(string) bool); ok && ignore(filepath.Join(path, entry.Name())) {
				continue
			}
			child := node.children[entry.Name()]
			if child == nil {
				child, err = readDirectoryNode(ctx, filepath.Join(path, entry.Name()))
				if err != nil {
					return nil, err
				}
			}
			copy.children[entry.Name()] = child
		}
	}
	copy.summarize()
	if unchangedIndexInfo(node.info, copy.info) && len(node.children) == len(copy.children) {
		unchanged := true
		for name, child := range node.children {
			unchanged = unchanged && copy.children[name] == child
		}
		if unchanged {
			return node, nil
		}
	}
	return copy, nil
}

func unchangedIndexInfo(a, b fs.FileInfo) bool {
	return sameFileInfo(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() &&
		a.ModTime().Equal(b.ModTime()) && searchFileTimes(a).change.Equal(searchFileTimes(b).change)
}

type directoryMeasurements struct {
	roots     map[string]*directoryNode
	summaries map[string]directorySize
}
type directoryMeasurementKey struct{}

func newDirectoryMeasurements(ctx context.Context, previous map[string]*directoryNode, changes *fileChanges) (*directoryMeasurements, error) {
	session := &directoryMeasurements{roots: map[string]*directoryNode{}}
	if summaryOnly, _ := ctx.Value(directorySummaryKey{}).(bool); summaryOnly {
		session.summaries = map[string]directorySize{}
		return session, nil
	}
	if changes == nil || changes.Rescan {
		return session, nil
	}
	for root, original := range previous {
		node := original
		for _, path := range changes.Paths {
			if path != root && pathWithinDirectory(root, path) {
				if flags := changes.Flags[path]; flags == 0 || flags&(watchCreated|watchRemoved|watchRenamed) != 0 {
					// An ancestor was replaced; old relative paths cannot be reused.
					node = nil
					break
				}
				continue
			}
			if !pathWithinDirectory(path, root) {
				continue
			}
			relative, _ := filepath.Rel(root, path)
			var parts []string
			if relative != "." {
				parts = strings.Split(relative, string(filepath.Separator))
			}
			var err error
			node, err = updateDirectoryNode(ctx, node, root, parts, changes.Flags[path])
			if err != nil {
				return nil, err
			}
			if node == nil {
				break
			}
		}
		if node != nil {
			session.roots[root] = node
		}
	}
	return session, nil
}

func (session *directoryMeasurements) measure(ctx context.Context, root string) (int64, time.Time, error) {
	if session.summaries != nil {
		total, err := measureDirectoryStream(ctx, root, session.summaries, func(path string, total directorySize) {
			session.summaries[path] = total
		})
		return total.size, total.modified, err
	}
	for ancestor := root; ; ancestor = filepath.Dir(ancestor) {
		if node := session.roots[ancestor]; node != nil {
			relative, _ := filepath.Rel(ancestor, root)
			if relative != "." {
				for _, part := range strings.Split(relative, string(filepath.Separator)) {
					if node != nil {
						node = node.children[part]
					}
				}
			}
			if node != nil {
				return node.size, node.modified, nil
			}
		}
		if filepath.Dir(ancestor) == ancestor {
			break
		}
	}
	// Children measured for earlier size updates are already fresh in this
	// session. Reuse them when summarizing their parent instead of walking twice.
	node, err := readDirectoryNodeReusing(ctx, root, strings.Clone(filepath.Base(root)), session.roots)
	if err != nil {
		return 0, time.Time{}, err
	}
	for path := range session.roots {
		if pathWithinDirectory(path, root) {
			delete(session.roots, path)
		}
	}
	session.roots[root] = node
	return node.size, node.modified, nil
}
