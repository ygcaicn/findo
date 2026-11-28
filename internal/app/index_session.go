package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type indexFile struct {
	path            string
	queryKey        string
	meta            indexMetadata
	existing        bool
	lock            *os.File
	revision, saved uint64
	nextSave        time.Time
}

type indexSession struct {
	kind                        indexKind
	queryOptions                options
	queryStore                  *sqliteList
	mu                          sync.Mutex
	opMu                        sync.Mutex
	saveMu                      sync.Mutex
	previewMu                   sync.Mutex
	ctx                         context.Context
	cancel                      context.CancelFunc
	done                        chan struct{}
	errors                      chan error
	files                       []*indexFile
	roots                       []string
	trees                       map[string]*directoryNode
	volumes                     map[string]string
	mustBuild                   map[string]bool
	complete                    map[string]bool
	since, cursor               uint64
	loaded, initialized, closed bool
	host                        string
}

func openIndexSession(opts options) (*indexSession, error) {
	if len(opts.indexRequests) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	session := &indexSession{ctx: ctx, cancel: cancel, done: make(chan struct{}), errors: make(chan error, 1), trees: map[string]*directoryNode{}, volumes: map[string]string{}, mustBuild: map[string]bool{}, complete: map[string]bool{}}
	session.kind, session.queryOptions = opts.indexKind, opts
	session.host = nativeIndexHostID()
	if session.host == "" {
		session.host, _ = os.Hostname()
	}
	current := currentWatchEventID()
	session.since, session.cursor = current, current
	if current == 0 {
		session.since = ^uint64(0)
	}
	cwd, _ := os.Getwd()
	query := indexQueryMetadata{Query: opts.query, Arguments: opts.originalArgs, Directory: cwd, ConfigFiles: opts.configFiles, UsedAt: time.Now().UTC()}
	requests := append([]indexRequest(nil), opts.indexRequests...)
	slices.SortFunc(requests, func(a, b indexRequest) int { return strings.Compare(a.path, b.path) })
	for _, request := range requests {
		lock, err := lockIndex(request.path)
		if err != nil {
			for _, file := range session.files {
				file.lock.Close()
			}
			cancel()
			return nil, err
		}
		meta := request.meta
		if !request.existing {
			meta.Version, meta.CreatedAt = 1, time.Now().UTC()
		}
		meta.Application, meta.Platform = "findo "+version, runtime.GOOS
		if len(meta.Origin.Arguments) == 0 {
			meta.Origin = query
		}
		var queries []indexQueryMetadata
		for _, previous := range meta.Queries {
			if previous.Query != query.Query || previous.Directory != query.Directory || !slices.Equal(previous.Arguments, query.Arguments) {
				queries = append(queries, previous)
			}
		}
		queries = append(queries, query)
		if len(queries) > 16 {
			queries = queries[len(queries)-16:]
		}
		meta.Queries = queries
		file := &indexFile{path: request.path, queryKey: request.queryKey, meta: meta, existing: request.existing, lock: lock, revision: 1}
		session.files = append(session.files, file)
		if request.existing && meta.Host == session.host && meta.Cursor > 0 && meta.Cursor < session.since {
			session.since, session.cursor = meta.Cursor, meta.Cursor
		}
		for _, root := range meta.Roots {
			session.roots = append(session.roots, root.Path)
			session.volumes[root.Path] = nativeIndexVolumeID(root.Path)
		}
	}
	slices.Sort(session.roots)
	session.roots = slices.Compact(session.roots)
	go session.autosave()
	return session, nil
}

func (session *indexSession) rootPaths() []string { return append([]string(nil), session.roots...) }

// Called only after the UI has applied preceding data batches. Cursor-only
// events must not overtake an active refresh or trigger another query pass.
func (session *indexSession) advanceCursor(cursor uint64) {
	session.mu.Lock()
	defer session.mu.Unlock()
	if !session.closed {
		session.cursor = max(session.cursor, cursor)
	}
}

func (session *indexSession) ignores(path string) bool {
	for _, file := range session.files {
		if path == file.path || path == file.path+".lock" || path == file.path+".view" || filepath.Dir(path) == filepath.Dir(file.path) && strings.HasPrefix(filepath.Base(path), "."+filepath.Base(file.path)+".tmp-") {
			return true
		}
	}
	return false
}

type indexIgnoreKey struct{}

func (session *indexSession) refresh(ctx context.Context, changes *fileChanges) error {
	force := map[string]bool{}
	for root := range session.mustBuild {
		force[root] = true
	}
	if !session.loaded {
		for _, file := range session.files {
			if file.existing {
				meta, trees, err := loadIndex(ctx, file.path)
				if err != nil {
					return fmt.Errorf("%s: %w", file.path, err)
				}
				for _, root := range meta.Roots {
					session.mu.Lock()
					if _, exists := session.trees[root.Path]; !exists {
						session.trees = maps.Clone(session.trees)
						session.trees[root.Path] = trees[root.Path]
					}
					session.complete[root.Path] = meta.Complete
					session.mu.Unlock()
					if !meta.Complete || meta.Host != session.host || meta.Platform != runtime.GOOS || meta.Cursor == 0 || root.Volume != session.volumes[root.Path] {
						force[root.Path] = true
					}
					current, err := os.Lstat(root.Path)
					cached := trees[root.Path]
					if err == nil && (cached == nil || !sameFileInfo(cached.info, current)) || os.IsNotExist(err) && cached != nil {
						force[root.Path] = true
					}
				}
			} else {
				for _, root := range file.meta.Roots {
					force[root.Path] = true
				}
			}
		}
		session.loaded = true
	}
	if session.initialized && changes == nil || changes != nil && changes.Rescan {
		for _, root := range session.roots {
			force[root] = true
		}
	}
	for root := range force {
		session.mustBuild[root] = true
	}
	volumes := make(map[string]string, len(session.volumes))
	for root, volume := range session.volumes {
		volumes[root] = volume
	}
	ctx = context.WithValue(ctx, indexIgnoreKey{}, session.ignores)
	next := make(map[string]*directoryNode, len(session.roots))
	changed := map[string]bool{}
	for _, root := range session.roots {
		if info, err := os.Lstat(root); err != nil {
			return fmt.Errorf("index root %s: %w", root, err)
		} else if !info.IsDir() {
			return fmt.Errorf("index root %s is not a directory", root)
		}
		original := session.trees[root]
		node := original
		if force[root] {
			var err error
			if !session.initialized && !session.complete[root] {
				node, err = readIndexCheckpoint(ctx, root, func(node *directoryNode) { session.checkpoint(root, node) })
			} else {
				node, err = readDirectoryNode(ctx, root)
			}
			if err != nil {
				return err
			}
			volumes[root] = nativeIndexVolumeID(root)
		} else if changes != nil {
			for _, path := range changes.Paths {
				if session.ignores(path) {
					continue
				}
				if path != root && pathWithinDirectory(root, path) {
					if flags := changes.Flags[path]; flags != 0 && flags&(watchCreated|watchRemoved|watchRenamed) == 0 {
						continue
					}
					var err error
					node, err = readDirectoryNode(ctx, root)
					if err != nil {
						return err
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
					return err
				}
			}
		}
		if node == nil {
			return fmt.Errorf("index root %s disappeared during refresh", root)
		}
		next[root] = node
		if node != original || force[root] {
			changed[root] = true
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return context.Canceled
	}
	session.trees, session.initialized = next, true
	session.volumes = volumes
	if session.complete == nil {
		session.complete = map[string]bool{}
	}
	for _, root := range session.roots {
		session.complete[root] = true
	}
	session.mustBuild = map[string]bool{}
	if changes != nil {
		session.cursor = max(session.cursor, changes.LastID)
	}
	for _, file := range session.files {
		for _, root := range file.meta.Roots {
			if changed[root.Path] {
				file.revision++
				break
			}
		}
	}
	return nil
}

func (session *indexSession) save(ctx context.Context) error {
	return session.saveAt(ctx, time.Time{})
}

func (session *indexSession) saveAt(ctx context.Context, now time.Time) error {
	if session.kind == indexQuery {
		session.mu.Lock()
		store := session.queryStore
		dirty := false
		for _, file := range session.files {
			dirty = dirty || file.saved != file.revision
		}
		session.mu.Unlock()
		if store == nil || !dirty {
			return nil
		}
		return session.writeQueryStore(ctx, store, true, !now.IsZero())
	}
	session.saveMu.Lock()
	defer session.saveMu.Unlock()
	session.mu.Lock()
	closed := session.closed
	session.mu.Unlock()
	if closed {
		return nil
	}
	var result error
	for _, file := range session.files {
		session.mu.Lock()
		if len(session.trees) == 0 || file.saved == file.revision || !now.IsZero() && now.Before(file.nextSave) {
			session.mu.Unlock()
			continue
		}
		meta, revision := file.meta, file.revision
		meta.Roots = append([]indexRootMetadata(nil), meta.Roots...)
		for index := range meta.Roots {
			meta.Roots[index].Volume = session.volumes[meta.Roots[index].Path]
		}
		meta.Host, meta.Cursor, meta.Complete = session.host, session.cursor, true
		for _, root := range meta.Roots {
			meta.Complete = meta.Complete && session.complete[root.Path]
		}
		meta.UpdatedAt = time.Now().UTC()
		trees := session.trees
		session.mu.Unlock()
		started := time.Now()
		err := writeIndex(ctx, file.path, meta, trees)
		session.mu.Lock()
		file.nextSave = time.Now().Add(max(30*time.Second, 10*time.Since(started)))
		if err == nil {
			file.saved = revision
		}
		session.mu.Unlock()
		if err != nil {
			result = errors.Join(result, fmt.Errorf("%s: %w", file.path, err))
		}
	}
	return result
}

func (session *indexSession) autosave() {
	defer close(session.done)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-session.ctx.Done():
			return
		case <-ticker.C:
			if err := session.saveAt(session.ctx, time.Now()); err != nil && !errors.Is(err, context.Canceled) {
				select {
				case session.errors <- err:
				default:
				}
			}
		}
	}
}

type indexSaveMsg struct{ err error }

func (session *indexSession) command() tea.Cmd {
	if session == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case <-session.ctx.Done():
			return nil
		case err := <-session.errors:
			return indexSaveMsg{err}
		}
	}
}

func (session *indexSession) Close() error {
	if session == nil {
		return nil
	}
	session.cancel()
	<-session.done
	session.opMu.Lock()
	defer session.opMu.Unlock()
	session.mu.Lock()
	if session.closed {
		session.mu.Unlock()
		return nil
	}
	session.mu.Unlock()
	err := session.save(context.Background())
	session.saveMu.Lock()
	defer session.saveMu.Unlock()
	session.mu.Lock()
	session.closed = true
	session.mu.Unlock()
	for _, file := range session.files {
		err = errors.Join(err, file.lock.Close())
	}
	return err
}

func (session *indexSession) printSummary(out io.Writer) error {
	if session == nil {
		return nil
	}
	for _, file := range session.files {
		info, err := os.Stat(file.path)
		if os.IsNotExist(err) {
			_, printErr := fmt.Fprintf(out, tr("\n索引：%s · 未保存\n"), safeText(file.path))
			if printErr != nil {
				return printErr
			}
			continue
		}
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, tr("\n索引：%s · %s\n"), safeText(file.path), formatBytes(indexStorageSize(file.path, info.Size()))); err != nil {
			return err
		}
	}
	return nil
}

func indexStorageSize(path string, size int64) int64 {
	if info, err := os.Stat(path + ".view"); err == nil {
		size += info.Size()
	}
	return size
}
