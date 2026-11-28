package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type treeIndex struct {
	store   *sqliteList
	program *treeProgram
}
type treeHit struct {
	ID    uint32
	File  fileEntry
	Match treeMatch
}
type treeRow struct {
	Display                               []byte
	Partial                               bool
	Modified                              time.Time
	Key, Title, Node, Anchor, PreviewPath string
	ID                                    uint32
	Count                                 int
	Size                                  int64
}

func buildTreeIndex(ctx context.Context, store *sqliteList, program *treeProgram) error {
	if program == nil {
		return nil
	}
	_, err := store.work.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tree_groups(id INTEGER PRIMARY KEY AUTOINCREMENT,key TEXT NOT NULL UNIQUE,parent TEXT NOT NULL,node TEXT NOT NULL,title TEXT NOT NULL,name_key TEXT NOT NULL,anchor TEXT NOT NULL,source TEXT NOT NULL,preview_path TEXT NOT NULL,display_json BLOB NOT NULL DEFAULT '{}');
CREATE INDEX IF NOT EXISTS tree_groups_parent ON tree_groups(parent);
CREATE TABLE IF NOT EXISTS tree_hits(node TEXT NOT NULL,entry_id INTEGER NOT NULL,root TEXT NOT NULL,values_json BLOB NOT NULL,PRIMARY KEY(node,entry_id,root));
CREATE TABLE IF NOT EXISTS tree_anchors(node TEXT NOT NULL,path TEXT NOT NULL,root TEXT NOT NULL,key TEXT NOT NULL,PRIMARY KEY(node,path,root));
CREATE TABLE IF NOT EXISTS tree_members(key TEXT NOT NULL,entry_id INTEGER NOT NULL,PRIMARY KEY(key,entry_id));
CREATE INDEX IF NOT EXISTS tree_members_entry ON tree_members(entry_id,key);
CREATE TABLE IF NOT EXISTS tree_stats(key TEXT PRIMARY KEY,members INTEGER NOT NULL DEFAULT 0,size INTEGER NOT NULL DEFAULT 0,partial INTEGER NOT NULL DEFAULT 0,modified INTEGER NOT NULL DEFAULT 0,nanos INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS tree_rows(parent TEXT NOT NULL,entry_id INTEGER NOT NULL,node TEXT NOT NULL,root TEXT NOT NULL,values_json BLOB,name_key TEXT NOT NULL,PRIMARY KEY(parent,entry_id));`)
	if err != nil {
		return err
	}
	tx, err := store.work.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"tree_groups", "tree_hits", "tree_anchors", "tree_members", "tree_rows", "tree_stats"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	insert, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO tree_hits(node,entry_id,root,values_json) VALUES(?,?,?,?)`)
	if err != nil {
		return err
	}
	rows, err := store.db.QueryContext(ctx, `SELECT id,path,size,modified,nanos,payload FROM entries WHERE matched=1 AND visible>=0 ORDER BY path`)
	if err != nil {
		insert.Close()
		return err
	}
	for rows.Next() {
		var id uint32
		var path string
		var size, seconds, nanos int64
		var payload []byte
		if err := rows.Scan(&id, &path, &size, &seconds, &nanos, &payload); err != nil {
			rows.Close()
			insert.Close()
			return err
		}
		file, err := decodeSQLiteEntry(path, size, seconds, nanos, payload)
		if err != nil {
			rows.Close()
			insert.Close()
			return err
		}
		if len(file.treeMatches) == 0 {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tree_rows VALUES('',?,'','',NULL,?)`, id, strings.ToLower(file.displayName())); err != nil {
				rows.Close()
				insert.Close()
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tree_members VALUES('',?)`, id); err != nil {
				rows.Close()
				insert.Close()
				return err
			}
		}
		for _, match := range file.treeMatches {
			values, err := json.Marshal(match.Values)
			if err != nil {
				rows.Close()
				insert.Close()
				return err
			}
			if _, err := insert.ExecContext(ctx, match.Node, id, match.Root, values); err != nil {
				rows.Close()
				insert.Close()
				return err
			}
		}
	}
	err = errors.Join(rows.Err(), rows.Close(), insert.Close())
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	tx, err = store.work.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	index := &treeIndex{store: store, program: program}
	var nodes []*ruleTreeNode
	for _, node := range program.Nodes {
		nodes = append(nodes, node)
	}
	sort.Slice(nodes, func(i, j int) bool {
		a, b := len(treeChain(nodes[i])), len(treeChain(nodes[j]))
		if a != b {
			return a < b
		}
		return nodes[i].ID < nodes[j].ID
	})
	// Directory anchors are available before descendants are attached. Queries
	// and joins always use exact paths; group labels and prefixes are not keys.
	for _, node := range nodes {
		if node.Spec.Aggregate == nil || !strings.Contains(node.Spec.Aggregate.ID, "{entry.path}") {
			continue
		}
		if err := index.hits(ctx, node.ID, true, func(hit treeHit) error {
			keys, err := index.groups(ctx, tx, node, hit, true)
			if err != nil {
				return err
			}
			if len(keys) == 0 {
				return nil
			}
			_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO tree_anchors VALUES(?,?,?,?)`, node.ID, hit.File.path, hit.Match.Root, keys[len(keys)-1])
			return err
		}); err != nil {
			return err
		}
	}
	for _, node := range nodes {
		if len(node.Children) > 0 {
			continue
		}
		if err := index.hits(ctx, node.ID, false, func(hit treeHit) error {
			keys, err := index.groups(ctx, tx, node, hit, false)
			if err != nil {
				return err
			}
			if keys == nil {
				return nil
			}
			parent := ""
			if len(keys) > 0 {
				parent = keys[len(keys)-1]
			}
			values, err := json.Marshal(hit.Match.Values)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tree_rows VALUES(?,?,?,?,?,?)`, parent, hit.ID, node.ID, hit.Match.Root, values, strings.ToLower(formatTreeEntry(hit.File, node, hit.Match.Root, hit.Match.Values).displayName())); err != nil {
				return err
			}
			for _, key := range append([]string{""}, keys...) {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tree_members VALUES(?,?)`, key, hit.ID); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if err := materializeTreeStats(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if store.tree == nil {
		store.tree = index
	}
	return nil
}

func (index *treeIndex) hits(ctx context.Context, node string, directories bool, consume func(treeHit) error) error {
	condition := ""
	if directories {
		condition = " AND e.directory=1"
	}
	rows, err := index.store.db.QueryContext(ctx, `SELECT e.id,e.path,e.size,e.modified,e.nanos,e.payload,h.root,h.values_json FROM tree_hits h JOIN entries e ON e.id=h.entry_id WHERE h.node=? AND e.matched=1 AND e.visible>=0`+condition+` ORDER BY e.path`, node)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hit treeHit
		var path string
		var size, seconds, nanos int64
		var payload, values []byte
		if err := rows.Scan(&hit.ID, &path, &size, &seconds, &nanos, &payload, &hit.Match.Root, &values); err != nil {
			return err
		}
		hit.File, err = decodeSQLiteEntry(path, size, seconds, nanos, payload)
		if err != nil {
			return err
		}
		hit.Match.Node = node
		if err := json.Unmarshal(values, &hit.Match.Values); err != nil {
			return err
		}
		if hit.Match.Values == nil {
			hit.Match.Values = map[string]string{}
		}
		if err := consume(hit); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (index *treeIndex) groups(ctx context.Context, tx *sql.Tx, node *ruleTreeNode, hit treeHit, anchor bool) ([]string, error) {
	keys := []string{}
	parent := ""
	unresolved := func(reason string) ([]string, error) {
		if anchor {
			return nil, nil
		}
		if hit.Match.Values == nil {
			hit.Match.Values = map[string]string{}
		}
		hit.Match.Values["_group_error"] = reason
		return keys, nil
	}
	for _, current := range treeChain(node) {
		aggregate := current.Spec.Aggregate
		if aggregate == nil {
			continue
		}
		if strings.Contains(aggregate.ID, "{entry.path}") && current != node {
			key := ""
			for path := filepath.Dir(hit.File.path); ; path = filepath.Dir(path) {
				err := tx.QueryRowContext(ctx, `SELECT key FROM tree_anchors WHERE node=? AND path=? AND root=?`, current.ID, path, hit.Match.Root).Scan(&key)
				if err == nil {
					break
				}
				if !errors.Is(err, sql.ErrNoRows) {
					return nil, err
				}
				if filepath.Dir(path) == path {
					break
				}
			}
			if key == "" {
				return unresolved("无法匹配所属目录，单独显示")
			}
			var expected string
			if err := tx.QueryRowContext(ctx, `SELECT parent FROM tree_groups WHERE key=?`, key).Scan(&expected); err != nil {
				return nil, err
			}
			if expected != parent {
				return unresolved("目录归属不一致，单独显示")
			}
			keys = append(keys, key)
			parent = key
			continue
		}
		fields := treeFields(hit.File, hit.Match.Root, treeNodeValues(hit.File, current.ID, hit.Match.Root, hit.Match.Values))
		local, valid := treeTemplate(aggregate.ID, fields)
		if !valid || local == "" {
			return unresolved("聚合 ID 缺少字段，单独显示")
		}
		title := aggregate.name()
		if title == "" {
			title = current.Spec.Name
		}
		title, valid = treeTemplate(title, fields)
		if !valid || title == "" {
			title = current.Spec.Name
		}
		source := ""
		if treeSourceBound(current) {
			source = hit.Match.Root
		}
		key := aggregateIdentity(parent, current.ID, source, local)
		anchorPath, previewPath := "", ""
		if current == node && anchor {
			anchorPath, previewPath = hit.File.path, hit.File.path
		}
		if anchorPath == "" && source != "" {
			anchorPath = hit.Match.Root
		}
		var existing string
		err := tx.QueryRowContext(ctx, `SELECT title FROM tree_groups WHERE key=?`, key).Scan(&existing)
		if err == nil && existing != safeText(title) {
			return nil, fmt.Errorf("rule %s: aggregate ID has conflicting names %q and %q", current.ID, existing, title)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if errors.Is(err, sql.ErrNoRows) {
			display, err := treeAggregateDisplay(current, hit, title, anchorPath, previewPath)
			if err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO tree_groups(key,parent,node,title,name_key,anchor,source,preview_path,display_json) VALUES(?,?,?,?,?,?,?,?,?)`, key, parent, current.ID, safeText(title), strings.ToLower(safeText(title)), anchorPath, source, previewPath, display); err != nil {
				return nil, err
			}
		}
		keys = append(keys, key)
		parent = key
	}
	return keys, nil
}

func treeSourceBound(node *ruleTreeNode) bool {
	for current := node; current != nil; current = current.Parent {
		if current.OwnsRoots || current.Spec.Roots != nil || current.OwnID != "" {
			return true
		}
	}
	return false
}

func (index *treeIndex) exists(key string) bool {
	if key == "" {
		return true
	}
	var found int
	return index.store.db.QueryRow(`SELECT 1 FROM tree_groups WHERE key=?`, key).Scan(&found) == nil
}
func (index *treeIndex) members(ctx context.Context, key string, consume func(uint32, int64) bool) error {
	rows, err := index.store.db.QueryContext(ctx, `SELECT e.id,e.size FROM tree_members m JOIN entries e ON e.id=m.entry_id WHERE m.key=? AND e.matched=1 AND e.visible>=0 ORDER BY e.path`, key)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint32
		var size int64
		if err := rows.Scan(&id, &size); err != nil {
			return err
		}
		if !consume(id, size) {
			return nil
		}
	}
	return rows.Err()
}

// Navigation reads materialized statistics for this scan/operation snapshot.
func (index *treeIndex) groupDetails(ctx context.Context, key string) (treeRow, error) {
	row := treeRow{Key: key}
	var seconds, nanos int64
	err := index.store.db.QueryRowContext(ctx, `SELECT members,size,partial,modified,nanos FROM tree_stats WHERE key=?`, key).Scan(&row.Count, &row.Size, &row.Partial, &seconds, &nanos)
	if errors.Is(err, sql.ErrNoRows) {
		return row, nil
	}
	if err == nil && row.Count > 0 {
		row.Modified = time.Unix(seconds, nanos)
	}
	return row, err
}
func (index *treeIndex) groupStats(ctx context.Context, key string) (int, int64, error) {
	row, err := index.groupDetails(ctx, key)
	return row.Count, row.Size, err
}

func (index *treeIndex) displayEntry(ctx context.Context, parent string, row treeRow) (fileEntry, error) {
	if row.Key != "" {
		style := aggregateDisplay{Icon: "▸", Tip: row.Anchor}
		if len(row.Display) > 0 {
			if err := json.Unmarshal(row.Display, &style); err != nil {
				return fileEntry{}, err
			}
		}
		secondary := entryCountLabel(row.Count, true)
		if style.Secondary != "" {
			secondary += " · " + style.Secondary
		}
		file := fileEntry{path: "\x00group:" + row.Key, name: row.Title, size: row.Size, modified: row.Modified, sizePartial: row.Partial, groupKey: row.Key, groupPreviewPath: row.PreviewPath, groupLocation: row.Anchor, covered: row.Count}
		file.presentation = entryPresentation{ready: true, icon: style.Icon, badges: style.Badges, name: row.Title, secondary: secondary, tip: style.Tip, category: "aggregate"}
		return file, nil
	}
	file, err := index.store.get(ctx, row.ID)
	if err != nil {
		return file, err
	}
	var root, node string
	var values []byte
	if err := index.store.db.QueryRowContext(ctx, `SELECT node,root,values_json FROM tree_rows WHERE parent=? AND entry_id=?`, parent, row.ID).Scan(&node, &root, &values); err != nil {
		return file, err
	}
	if definition := index.program.Nodes[node]; definition != nil {
		var metadata map[string]string
		if len(values) > 0 {
			if err := json.Unmarshal(values, &metadata); err != nil {
				return file, err
			}
		}
		file = formatTreeEntry(file, definition, root, metadata)
	}
	return file, nil
}

func formatTreeEntry(file fileEntry, definition *ruleTreeNode, root string, metadata map[string]string) fileEntry {
	if file.presentation.templateRules != [4]string{} {
		file.presentation.treeContext = &treePresentationContext{node: definition.ID, root: root, values: metadata}
		renderEntryPresentation(&file)
	}
	inherited := [5]bool{}
	for _, ancestor := range treeChain(definition) {
		display := ancestor.Spec.Display.localized()
		declared := [5]bool{display.Name != nil, display.Secondary != nil, display.Tip != nil, display.Icon != nil, display.Badges != nil}
		if ancestor.Spec.inlineClassification() {
			if !inherited[0] {
				display.Name = nil
			}
			if !inherited[1] {
				display.Secondary = nil
			}
			if !inherited[2] {
				display.Tip = nil
			}
			if !inherited[3] {
				display.Icon = nil
			}
			if !inherited[4] {
				display.Badges = nil
			}
		}
		for i := range inherited {
			inherited[i] = inherited[i] || declared[i]
		}
		fields := treeFields(file, root, treeNodeValues(file, ancestor.ID, root, metadata))
		if display.Name != nil {
			name, valid := treeTemplate(*display.Name, fields)
			if (!valid || name == "") && display.Fallback != nil {
				name, _ = treeTemplate(*display.Fallback, fields)
			}
			if name != "" {
				file.presentation.name = safeText(name)
			}
		}
		if display.Tip != nil {
			tip, _ := treeTemplate(*display.Tip, fields)
			file.presentation.tip = safeText(tip)
		}
		if display.Secondary != nil {
			secondary, _ := treeTemplate(*display.Secondary, fields)
			file.presentation.secondary = safeText(secondary)
		}
		if display.Badges != nil {
			file.presentation.badges = append([]string(nil), (*display.Badges)...)
		}
		if display.Icon != nil {
			file.presentation.icon = safeIcon(*display.Icon)
		}
	}
	if reason := metadata["_group_error"]; reason != "" {
		if file.presentation.tip != "" {
			file.presentation.tip += " · "
		}
		file.presentation.tip += tr(reason)
	}
	return file
}
