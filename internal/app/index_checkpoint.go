package app

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// Active recursion frames are private to the scanner. A checkpoint copies only
// those frames; completed subtrees are immutable and shared with the saver.
func readIndexCheckpoint(ctx context.Context, root string, publish func(*directoryNode)) (*directoryNode, error) {
	type frame struct {
		name string
		node *directoryNode
	}
	var stack []frame
	next := time.Now().Add(2 * time.Second)
	checkpoint := func() {
		var child *directoryNode
		for i := len(stack) - 1; i >= 0; i-- {
			copy := *stack[i].node
			copy.children = maps.Clone(copy.children)
			if child != nil {
				copy.children[stack[i+1].name] = child
			}
			copy.summarize()
			child = &copy
		}
		if child != nil {
			publish(child)
		}
		next = time.Now().Add(2 * time.Second)
	}
	var read func(string) (*directoryNode, error)
	read = func(path string) (*directoryNode, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		node := &directoryNode{info: compactFileInfo(info, filepath.Base(path))}
		if info.IsDir() {
			node.children = map[string]*directoryNode{}
			stack = append(stack, frame{filepath.Base(path), node})
			defer func() { stack = stack[:len(stack)-1] }()
			entries, err := os.ReadDir(path)
			if err != nil {
				return nil, err
			}
			for _, entry := range entries {
				childPath := filepath.Join(path, entry.Name())
				if ignore, ok := ctx.Value(indexIgnoreKey{}).(func(string) bool); ok && ignore(childPath) {
					continue
				}
				child, err := read(childPath)
				if child != nil {
					node.children[entry.Name()] = child
				}
				if err != nil {
					node.summarize()
					return node, err
				}
				if time.Now().After(next) {
					checkpoint()
				}
			}
		}
		node.summarize()
		return node, nil
	}
	node, err := read(root)
	if node != nil {
		publish(node)
	}
	return node, err
}

func (session *indexSession) checkpoint(root string, node *directoryNode) {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return
	}
	session.trees = maps.Clone(session.trees)
	session.trees[root] = node
	session.complete[root] = false
	for _, file := range session.files {
		for _, source := range file.meta.Roots {
			if source.Path == root {
				file.revision++
				break
			}
		}
	}
}
