package app

import (
	"context"
	"database/sql"
	"os"
	"strings"
)

// Compute the snapshot once, outside navigation/rendering. Reading members in
// path order lets known directories cover descendants without a correlated
// member-by-member SQL search. Memory is bounded by pending directory prefixes.
func materializeTreeStats(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO tree_stats(key) SELECT key FROM tree_groups UNION ALL SELECT ''`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.key,e.path,e.size,e.directory,e.modified,e.nanos FROM tree_members m JOIN entries e ON e.id=m.entry_id WHERE e.matched=1 AND e.visible>=0 ORDER BY m.key,e.path`)
	if err != nil {
		return err
	}
	defer rows.Close()
	update, err := tx.PrepareContext(ctx, `UPDATE tree_stats SET members=?,size=?,partial=?,modified=?,nanos=? WHERE key=?`)
	if err != nil {
		return err
	}
	defer update.Close()
	type directoryRange struct{ prefix, end string }
	var directories []directoryRange
	var key string
	count, size, partial := 0, int64(0), false
	var seconds, nanos int64
	flush := func() error {
		if count == 0 {
			return nil
		}
		_, err := update.ExecContext(ctx, count, size, partial, seconds, nanos, key)
		return err
	}
	for rows.Next() {
		var group, path string
		var bytes, modified, fraction int64
		var directory bool
		if err := rows.Scan(&group, &path, &bytes, &directory, &modified, &fraction); err != nil {
			return err
		}
		if group != key {
			if err := flush(); err != nil {
				return err
			}
			key, count, size, partial, seconds, nanos = group, 0, 0, false, 0, 0
			directories = directories[:0]
		}
		if count == 0 || modified > seconds || modified == seconds && fraction > nanos {
			seconds, nanos = modified, fraction
		}
		count++
		// "a-1" sorts between "a" and "a/file". Keep a pending ancestor
		// until its prefix range ends, even when the current path is outside it.
		for len(directories) > 0 && path >= directories[len(directories)-1].end {
			directories = directories[:len(directories)-1]
		}
		if len(directories) > 0 && strings.HasPrefix(path, directories[len(directories)-1].prefix) {
			continue
		}
		if bytes < 0 {
			partial = true
			continue
		}
		size += bytes
		if directory {
			base := strings.TrimRight(path, string(os.PathSeparator))
			directories = append(directories, directoryRange{base + string(os.PathSeparator), base + string(os.PathSeparator+1)})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return flush()
}
