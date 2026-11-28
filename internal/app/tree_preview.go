package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const treePreviewLimit = 1000

// Logical rows have no filesystem object. Preview a bounded snapshot of their
// immediate children, retaining navigation and operations on the original row.
func (p *previewController) groupSnapshot(index *treeIndex, file fileEntry) (string, error) {
	ctx := context.Background()
	var content strings.Builder
	fmt.Fprintf(&content, "%s\n%s · %s\n\n", safeText(file.name), entryCountLabel(file.covered, true), file.sizeText())
	rows, err := index.store.db.QueryContext(ctx, `SELECT name,path,kind FROM (
SELECT title name,'' path,1 kind FROM tree_groups WHERE parent=?
UNION ALL SELECT e.name_key name,e.path,0 kind FROM tree_rows r JOIN entries e ON e.id=r.entry_id WHERE r.parent=? AND e.matched=1 AND e.visible>=0
) ORDER BY name,path LIMIT ?`, file.groupKey, file.groupKey, treePreviewLimit+1)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var name, path string
		var kind int
		if err := rows.Scan(&name, &path, &kind); err != nil {
			return "", err
		}
		if count == treePreviewLimit {
			fmt.Fprintf(&content, "\n%s\n", tr("仅预览前 1000 项，进入分组查看全部条目"))
			break
		}
		if kind == 1 {
			fmt.Fprintf(&content, "▸ %s\n", safeText(name))
		} else {
			fmt.Fprintf(&content, "%s\n", safeText(path))
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if count == 0 {
		fmt.Fprintln(&content, tr("组内没有可操作条目"))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return "", fmt.Errorf("preview is closed")
	}
	if p.artifactDir == "" {
		p.artifactDir, err = os.MkdirTemp("", "findo-group-preview-")
		if err != nil {
			return "", err
		}
	}
	path := filepath.Join(p.artifactDir, file.groupKey+".txt")
	if err := os.WriteFile(path, []byte(content.String()), 0600); err != nil {
		return "", err
	}
	return path, nil
}
