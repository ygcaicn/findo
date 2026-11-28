package app

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

func configureQueryIndexOptions(opts *options, requests []indexRequest, automatic bool, args []string) error {
	var roots []string
	for _, target := range append(append([]scanTarget(nil), opts.plan.roots...), opts.targets...) {
		roots = append(roots, target.root)
	}
	slices.Sort(roots)
	roots = slices.Compact(roots)
	var minimal []string
	for _, root := range roots {
		covered := false
		for _, parent := range minimal {
			covered = covered || pathWithinDirectory(root, parent)
		}
		if !covered {
			minimal = append(minimal, root)
		}
	}
	if len(minimal) == 0 {
		return fmt.Errorf("%s", tr("没有可建立索引的扫描根"))
	}
	key, err := queryIndexKey(opts, minimal)
	if err != nil {
		return err
	}
	opts.indexKey = key
	if automatic {
		cache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		path, err := absoluteIndexPath(filepath.Join(cache, "findo", "indexes", "query-"+key[:24]+".fo"))
		if err != nil {
			return err
		}
		request := indexRequest{path: path}
		meta, err := indexHeader(path)
		if err == nil {
			request.meta, request.existing = meta, true
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("%s: %w", path, err)
		}
		requests = append(requests, request)
	}
	seen := map[string]bool{}
	for _, request := range requests {
		if seen[request.path] {
			continue
		}
		seen[request.path] = true
		if request.existing && request.meta.kind() != indexQuery {
			return fmt.Errorf(tr("索引类型与参数不符：%s；完整根索引使用 --index-root，查询结果索引使用 --index"), request.path)
		}
		request.queryKey = key
		if len(requests) > 1 && request.existing {
			var covered []string
			for _, root := range request.meta.Roots {
				covered = append(covered, root.Path)
			}
			request.queryKey, err = queryIndexKey(opts, covered)
			if err != nil {
				return err
			}
		} else if !request.existing || request.meta.QueryKey != key {
			request.meta.Roots = nil
			for _, root := range minimal {
				request.meta.Roots = append(request.meta.Roots, indexRootMetadata{Path: root})
			}
		}
		request.meta.Kind = indexQuery
		opts.indexRequests = append(opts.indexRequests, request)
	}
	opts.originalArgs = append([]string(nil), args...)
	return nil
}

func queryIndexKey(opts *options, roots []string) (string, error) {
	// Hash semantic inputs, not raw CLI arguments or automatically generated
	// collection names. Native path predicates also depend on root spelling.
	var nativeRoots []string
	if opts.find.active() || opts.plan != nil && queryUsesFindPaths(opts.plan.node) {
		for _, root := range opts.ruleRoots {
			nativeRoots = append(nativeRoots, root.findRoot)
		}
		slices.Sort(nativeRoots)
	}
	collect := ""
	if opts.collectExplicit {
		collect = opts.collectPath
	}
	hash := sha256.New()
	encoder := &indexEncoder{writer: hash}
	for _, value := range []string{"findo-query-v3", version, runtime.GOOS, opts.query, opts.initialQuery, opts.icons, language(), collect} {
		encoder.text(value)
	}
	for _, values := range [][]string{roots, nativeRoots, opts.find.flags, opts.find.expression, opts.configFiles} {
		encoder.u(uint64(len(values)))
		for _, value := range values {
			encoder.text(value)
		}
	}
	for _, path := range opts.configFiles {
		content, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		encoder.text(string(content))
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), encoder.err
}

// Query bodies are flat rows. They never contain a complete directory tree,
// including for directory results (whose aggregate metadata lives in payload).
func loadQueryIndex(ctx context.Context, path string, consume func(fileEntry)) (indexMetadata, error) {
	file, err := os.Open(path)
	if err != nil {
		return indexMetadata{}, err
	}
	defer file.Close()
	meta, err := readIndexHeader(file)
	if err != nil {
		return meta, err
	}
	if meta.kind() != indexQuery {
		return meta, fmt.Errorf("not a query result index")
	}
	compressed, err := zstd.NewReader(file, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
	if err != nil {
		return meta, err
	}
	defer compressed.Close()
	decoder := &indexDecoder{reader: bufio.NewReaderSize(compressed, 128*1024)}
	for i := uint64(0); i < meta.Entries; i++ {
		if err := ctx.Err(); err != nil {
			return meta, err
		}
		path := decoder.text()
		size, modified := decoder.i(), decoder.stamp(0)
		payload := decoder.text()
		if decoder.err != nil {
			return meta, decoder.err
		}
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, 0) {
			return meta, fmt.Errorf("invalid .fo result path")
		}
		entry, err := decodeSQLiteEntry(path, size, modified.Unix(), int64(modified.Nanosecond()), []byte(payload))
		if err != nil {
			return meta, err
		}
		consume(entry)
	}
	if _, err := decoder.reader.ReadByte(); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("trailing .fo query data")
		}
		return meta, err
	}
	return meta, nil
}

func (plan *queryPlan) scanQueryIndex(ctx context.Context, changes *fileChanges, excluded ...string) scanResult {
	session := plan.index
	session.opMu.Lock()
	defer session.opMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(session.ctx, cancel)
	defer stop()
	defer cancel()
	if err := ctx.Err(); err != nil {
		return scanResult{err: err}
	}
	for _, root := range session.roots {
		if info, err := os.Lstat(root); err != nil {
			return scanResult{err: fmt.Errorf("index root %s: %w", root, err)}
		} else if !info.IsDir() {
			return scanResult{err: fmt.Errorf("index root %s is not a directory", root)}
		}
	}
	canLoad := !session.initialized && changes == nil && !session.queryOptions.autoRefresh
	for _, file := range session.files {
		canLoad = canLoad && file.existing && file.meta.QueryKey == file.queryKey && file.meta.Complete && file.meta.Host == session.host
	}
	if canLoad {
		result := scanResult{targets: append([]scanTarget(nil), session.queryOptions.targets...), materialized: true}
		sink, _ := ctx.Value(sqliteSinkKey{}).(*sqliteListWriter)
		var entries entryBuilder
		var seen map[string]bool
		if len(session.files) > 1 {
			seen = map[string]bool{}
		}
		for _, file := range session.files {
			_, err := loadQueryIndex(ctx, file.path, func(entry fileEntry) {
				if seen[entry.path] {
					return
				}
				if seen != nil {
					seen[entry.path] = true
				}
				if sink != nil {
					sink.append(entry)
				} else {
					entries.append(entry)
				}
				result.bytes += entry.size
			})
			if err != nil {
				return scanResult{err: fmt.Errorf("%s: %w", file.path, err)}
			}
		}
		if sink != nil {
			result.err = sink.err
		}
		result.files = entries.finish()
		session.initialized, session.loaded = result.err == nil, true
		return result
	}
	ctx = context.WithValue(ctx, indexIgnoreKey{}, session.ignores)
	// Re-evaluate the source query on refresh: checking only cached paths would
	// miss new matches and paths which became eligible after metadata changes.
	result := plan.scanDirect(ctx, nil, nil, excluded...)
	if result.err == nil && result.skipped == 0 {
		if sink, _ := ctx.Value(sqliteSinkKey{}).(*sqliteListWriter); sink == nil {
			result.err = session.writeQueryResults(ctx, uint64(len(result.files)), func(emit func(fileEntry) error) error {
				for _, entry := range result.files {
					if err := emit(entry); err != nil {
						return err
					}
				}
				return nil
			})
		}
		session.initialized = result.err == nil
	}
	return result
}

func (session *indexSession) saveQueryStore(ctx context.Context, store *sqliteList) error {
	session.opMu.Lock()
	defer session.opMu.Unlock()
	session.mu.Lock()
	if session.queryStore != store {
		for _, file := range session.files {
			file.revision++
		}
	}
	session.queryStore = store
	session.mu.Unlock()
	return session.writeQueryStore(ctx, store, true, true)
}

func (session *indexSession) writeQueryStore(ctx context.Context, store *sqliteList, complete, automatic bool) error {
	count, _, _ := store.statistics()
	return session.writeQueryResultsState(ctx, uint64(count), complete, automatic, func(emit func(fileEntry) error) error {
		condition := "visible=1"
		if store.revealCovered {
			condition = "matched=1 AND visible>=0"
		}
		rows, err := store.work.QueryContext(ctx, `SELECT path,size,modified,nanos,payload FROM entries WHERE `+condition+` ORDER BY path`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var path string
			var size, seconds, nanos int64
			var payload []byte
			if err := rows.Scan(&path, &size, &seconds, &nanos, &payload); err != nil {
				return err
			}
			entry, err := decodeSQLiteEntry(path, size, seconds, nanos, payload)
			if err != nil {
				return err
			}
			if err := emit(entry); err != nil {
				return err
			}
		}
		return rows.Err()
	})
}

func (session *indexSession) writeQueryResults(ctx context.Context, count uint64, each func(func(fileEntry) error) error) error {
	return session.writeQueryResultsState(ctx, count, true, false, each)
}

func (session *indexSession) writeQueryResultsState(ctx context.Context, count uint64, complete, automatic bool, each func(func(fileEntry) error) error) error {
	session.saveMu.Lock()
	defer session.saveMu.Unlock()
	session.mu.Lock()
	closed := session.closed
	session.mu.Unlock()
	if closed {
		return context.Canceled
	}
	var result error
	for _, file := range session.files {
		session.mu.Lock()
		meta := file.meta
		revision := file.revision
		if complete && automatic && file.saved == revision {
			session.mu.Unlock()
			continue
		}
		if !complete && meta.Complete || automatic && time.Now().Before(file.nextSave) && (meta.Complete || !complete) {
			session.mu.Unlock()
			continue
		}
		session.mu.Unlock()
		accept := func(entry fileEntry) bool {
			if len(session.files) == 1 {
				return true
			}
			for _, root := range meta.Roots {
				if pathWithinDirectory(entry.path, root.Path) {
					return true
				}
			}
			// Native symlink traversal can produce results outside source roots.
			for _, root := range session.roots {
				if pathWithinDirectory(entry.path, root) {
					return false
				}
			}
			return true
		}
		entries := count
		if len(session.files) > 1 {
			entries = 0
			if err := each(func(entry fileEntry) error {
				if accept(entry) {
					entries++
				}
				return ctx.Err()
			}); err != nil {
				return err
			}
		}
		meta.Kind, meta.QueryKey, meta.Entries = indexQuery, file.queryKey, entries
		meta.Host, meta.Platform = session.host, runtime.GOOS
		meta.UpdatedAt, meta.Complete = time.Now().UTC(), complete
		meta.Cursor = 0 // Query refreshes rescan sources; they never replay a partial tree.
		started := time.Now()
		err := writeIndexContent(ctx, file.path, meta, func(encoder *indexEncoder) error {
			return each(func(entry fileEntry) error {
				if !accept(entry) {
					return nil
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				payload, err := encodeSQLiteEntry(entry)
				if err != nil {
					return err
				}
				encoder.text(entry.path)
				encoder.i(entry.size)
				encoder.stamp(entry.modified, 0)
				encoder.text(string(payload))
				return encoder.err
			})
		})
		if err != nil {
			result = errors.Join(result, fmt.Errorf("%s: %w", file.path, err))
		}
		session.mu.Lock()
		file.nextSave = time.Now().Add(max(30*time.Second, 10*time.Since(started)))
		// A concurrent first-screen update owns Preview; preserve that pointer.
		meta.Preview = file.meta.Preview
		if err == nil {
			file.meta = meta
			if complete {
				file.saved = revision
			}
		}
		session.mu.Unlock()
	}
	return result
}
