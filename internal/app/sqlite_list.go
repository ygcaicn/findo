package app

import (
	"container/list"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Runtime rows live on disk. Only stable IDs, a compact order index and a small
// working-set cache belong in the UI; no map or slice of all fat file entries.
type sqliteList struct {
	tree          *treeIndex
	db            *sql.DB
	work          *sql.DB
	path          string
	mu            sync.Mutex
	cache         map[uint32]*list.Element
	lru           *list.List
	count         int
	bytes         int64
	directories   int
	revealCovered bool
}
type cachedSQLiteEntry struct {
	id   uint32
	file fileEntry
}

func (store *sqliteList) statistics() (int, int64, int) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.count, store.bytes, store.directories
}
func (store *sqliteList) refreshStats(ctx context.Context) error {
	var count, dirs int
	var bytes int64
	statement := `SELECT count(*),coalesce(sum(max(size,0)),0),coalesce(sum(directory),0) FROM entries WHERE visible=1`
	if store.revealCovered {
		statement = `SELECT count(*),coalesce(sum(CASE WHEN visible=1 THEN max(size,0) ELSE 0 END),0),coalesce(sum(directory),0) FROM entries WHERE matched=1 AND visible>=0`
	}
	if err := store.work.QueryRowContext(ctx, statement).Scan(&count, &bytes, &dirs); err != nil {
		return err
	}
	store.mu.Lock()
	store.count, store.bytes, store.directories = count, bytes, dirs
	store.cache = map[uint32]*list.Element{}
	store.lru.Init()
	store.mu.Unlock()
	return nil
}

type sqlitePresentation struct {
	Ready                                        bool
	Icon, Name, Secondary, Tip, Category, Format string
	ProjectName, ProjectPath, ProjectShort       string
	Templates                                    [4]string
	TemplateRules                                [4]string
	Labels, Badges, Errors                       []string
	Metadata                                     map[string]string
}
type sqliteEntryPayload struct {
	Tree                                   []treeMatch
	TreeReady                              bool
	Mode                                   uint32
	RawSize                                int64
	Device, Inode                          uint64
	Times                                  [4]time.Time
	Presentation                           sqlitePresentation
	Rules, RuleKeys                        []string
	Known, Matched                         uint64
	Covered                                int
	Label, Project, Category, ProjectTitle string
}

func openSQLiteList() (*sqliteList, error) {
	file, err := os.CreateTemp("", "findo-rows-*.sqlite")
	if err != nil {
		return nil, err
	}
	path := file.Name()
	file.Close()
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String() + "?_journal_mode=WAL&_synchronous=NORMAL&_cache_size=-8192&_busy_timeout=1000&_temp_store=FILE&_mmap_size=0"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	db.SetMaxOpenConns(1)
	work, err := sql.Open("sqlite3", dsn)
	if err != nil {
		db.Close()
		os.Remove(path)
		return nil, err
	}
	work.SetMaxOpenConns(2)
	store := &sqliteList{db: db, work: work, path: path, cache: map[uint32]*list.Element{}, lru: list.New()}
	_, err = db.Exec(`PRAGMA mmap_size=0; PRAGMA temp_store=FILE;
CREATE TABLE entries(id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT NOT NULL UNIQUE, size INTEGER NOT NULL, modified INTEGER NOT NULL, nanos INTEGER NOT NULL, name_key TEXT NOT NULL, directory INTEGER NOT NULL, payload BLOB NOT NULL, visible INTEGER NOT NULL DEFAULT 1,matched INTEGER NOT NULL DEFAULT 1);
CREATE TABLE selection(id INTEGER PRIMARY KEY REFERENCES entries(id) ON DELETE CASCADE);
CREATE INDEX entry_order_size ON entries(visible,size DESC,name_key,path);
CREATE INDEX entry_directories ON entries(path) WHERE directory=1 AND matched=1 AND visible>=0;`)
	if err != nil {
		store.Close()
		return nil, err
	}
	return store, nil
}

func encodeSQLiteEntry(file fileEntry) ([]byte, error) {
	info := file.info
	if info == nil {
		return nil, fmt.Errorf("file metadata missing: %s", file.path)
	}
	device, inode, _ := fileIdentity(info)
	times := searchFileTimes(info)
	view := file.presentation
	if view.name == filepath.Base(file.path) {
		view.name = ""
	}
	return encodeSQLitePayload(sqliteEntryPayload{Mode: uint32(info.Mode()), RawSize: info.Size(), Device: device, Inode: inode,
		Times: [4]time.Time{info.ModTime(), times.access, times.change, times.birth},
		Presentation: sqlitePresentation{Ready: view.ready, Icon: view.icon, Name: view.name, Secondary: view.secondary, Tip: view.tip, Category: view.category, Format: view.format,
			ProjectName: view.projectName, ProjectPath: view.projectPath, ProjectShort: view.projectShort, Templates: [4]string{view.nameTemplate, view.fallbackTemplate, view.secondaryTemplate, view.tipTemplate}, TemplateRules: view.templateRules, Labels: view.labels, Badges: view.badges, Errors: view.resolverErrors, Metadata: view.metadata},
		Rules: file.rules, RuleKeys: file.ruleKeys, Known: file.ruleKnown, Matched: file.ruleMatched, Covered: file.covered, Label: file.label, Project: file.project, Category: file.category, ProjectTitle: file.projectTitle, Tree: file.treeMatches, TreeReady: file.treeReady})
}

func decodeSQLiteEntry(path string, size, seconds, nanos int64, data []byte) (fileEntry, error) {
	var value sqliteEntryPayload
	if err := decodeSQLitePayload(data, &value); err != nil {
		return fileEntry{}, err
	}
	view := value.Presentation
	if view.Name == "" {
		view.Name = filepath.Base(path)
	}
	info := &indexedFileInfo{name: filepath.Base(path), mode: fs.FileMode(value.Mode), size: value.RawSize, modified: value.Times[0], times: searchTimes{access: value.Times[1], change: value.Times[2], birth: value.Times[3]}, device: value.Device, inode: value.Inode}
	return fileEntry{path: path, name: info.name, size: size, modified: time.Unix(seconds, nanos), info: info, rules: value.Rules, ruleKeys: value.RuleKeys, ruleKnown: value.Known, ruleMatched: value.Matched, covered: value.Covered, label: value.Label, project: value.Project, category: value.Category, projectTitle: value.ProjectTitle, treeMatches: value.Tree, treeReady: value.TreeReady,
		presentation: entryPresentation{ready: view.Ready, icon: view.Icon, name: view.Name, secondary: view.Secondary, tip: view.Tip, category: view.Category, format: view.Format, projectName: view.ProjectName, projectPath: view.ProjectPath, projectShort: view.ProjectShort, nameTemplate: view.Templates[0], fallbackTemplate: view.Templates[1], secondaryTemplate: view.Templates[2], tipTemplate: view.Templates[3], templateRules: view.TemplateRules, labels: view.Labels, badges: view.Badges, resolverErrors: view.Errors, metadata: view.Metadata}}, nil
}

type sqliteListWriter struct {
	store      *sqliteList
	tx         *sql.Tx
	insert     *sql.Stmt
	err        error
	observe    func(fileEntry) error
	checkpoint func() error
	omit       func(fileEntry) bool
}

func (store *sqliteList) writer(ctx context.Context) (*sqliteListWriter, error) {
	writer := &sqliteListWriter{store: store}
	if err := writer.begin(ctx); err != nil {
		return nil, err
	}
	return writer, nil
}
func (writer *sqliteListWriter) begin(ctx context.Context) error {
	tx, err := writer.store.work.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	statement, err := tx.PrepareContext(ctx, `INSERT INTO entries(path,size,modified,nanos,name_key,directory,payload) VALUES(?,?,?,?,?,?,?) ON CONFLICT(path) DO UPDATE SET size=excluded.size,modified=excluded.modified,nanos=excluded.nanos,name_key=excluded.name_key,directory=excluded.directory,payload=excluded.payload,visible=1,matched=1`)
	if err != nil {
		tx.Rollback()
		return err
	}
	writer.tx, writer.insert = tx, statement
	return nil
}
func (writer *sqliteListWriter) commit() error {
	if writer.err != nil {
		return writer.err
	}
	if err := writer.insert.Close(); err != nil {
		return err
	}
	return writer.tx.Commit()
}
func (writer *sqliteListWriter) append(file fileEntry) {
	if writer.err != nil || writer.omit != nil && writer.omit(file) {
		return
	}
	if !file.presentation.ready {
		file.presentation = basePresentation(file)
	}
	if file.presentation.projectPath != "" && file.presentation.projectShort == "" {
		file.presentation.projectShort = compactHomePath(file.presentation.projectPath)
		renderEntryPresentation(&file)
	}
	data, err := encodeSQLiteEntry(file)
	if err != nil {
		writer.err = err
		return
	}

	key := makeFileSortKey(&file, nameAscending)
	_, writer.err = writer.insert.Exec(file.path, file.size, file.modified.Unix(), file.modified.Nanosecond(), key.name, file.isDirectory(), data)
	if writer.err == nil && writer.observe != nil {
		writer.err = writer.observe(file)
	}
}
func (writer *sqliteListWriter) finish(ctx context.Context) error {
	defer writer.insert.Close()
	if writer.err != nil {
		writer.tx.Rollback()
		return writer.err
	}
	if err := writer.commit(); err != nil {
		return err
	}
	return writer.store.refreshStats(ctx)
}

func sqliteOrderClause(mode sortMode) string {
	switch mode {
	case sizeAscending:
		return "size,name_key,path"
	case nameAscending:
		return "name_key,path"
	case nameDescending:
		return "name_key DESC,path"
	case modifiedAscending:
		return "modified,nanos,name_key,path"
	case modifiedDescending:
		return "modified DESC,nanos DESC,name_key,path"
	default:
		return "size DESC,name_key,path"
	}
}
func searchNeedsPayload(node *searchNode) bool {
	if node == nil {
		return false
	}
	if node.binding != nil {
		return true
	}
	if node.kind == searchTerm {
		switch node.token.mode {
		case "", "name", "iname", "path", "ipath", "re", "regex", "match", "imath", "size", "mtime", "mmin", "type":
		default:
			return true
		}
	}
	for _, child := range node.children {
		if searchNeedsPayload(child) {
			return true
		}
	}
	return false
}
func (store *sqliteList) orderedIDs(ctx context.Context, mode sortMode, query listSearch, progress func(int)) ([]uint32, error) {
	return store.streamOrderedIDs(ctx, mode, query, progress, nil)
}
func (store *sqliteList) streamOrderedIDs(ctx context.Context, mode sortMode, query listSearch, progress func(int), emit func([]uint32) error) ([]uint32, error) {
	directories, err := store.matchingViewDirectories(ctx, query)
	if err != nil {
		return nil, err
	}
	columns := "id"
	payload := query.match != nil && searchNeedsPayload(query.node)
	if query.match != nil {
		columns += ",path,size,modified,nanos,directory"
		if payload {
			columns += ",payload"
		}
	} else if store.revealCovered {
		columns += ",path"
	}
	condition := "visible=1"
	if store.revealCovered {
		condition = "matched=1 AND visible>=0"
	}
	rows, err := store.work.QueryContext(ctx, "SELECT "+columns+" FROM entries WHERE "+condition+" ORDER BY "+sqliteOrderClause(mode))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	count, _, _ := store.statistics()
	capacity := count
	if emit != nil {
		capacity = min(4096, count)
	}
	ids := make([]uint32, 0, capacity)
	now, last := time.Now(), time.Now()
	processed, emitted := 0, false
	for rows.Next() {
		var id uint32
		var path string
		matched := true
		if query.match == nil {
			if store.revealCovered {
				err = rows.Scan(&id, &path)
			} else {
				err = rows.Scan(&id)
			}
		} else {
			var size, seconds, nanos int64
			var directory bool
			var data []byte
			fields := []any{&id, &path, &size, &seconds, &nanos, &directory}
			if payload {
				fields = append(fields, &data)
			}
			err = rows.Scan(fields...)
			if err == nil {
				file := fileEntry{path: path, name: filepath.Base(path), size: size, modified: time.Unix(seconds, nanos)}
				if payload {
					file, err = decodeSQLiteEntry(path, size, seconds, nanos, data)
				} else {
					mode := fs.FileMode(0644)
					if directory {
						mode |= fs.ModeDir
					}
					file.info = &indexedFileInfo{name: file.name, size: size, modified: file.modified, mode: mode}
				}
				if err == nil {
					matched = query.matchesAt(file, now)
				}
			}
		}
		if err != nil {
			return nil, err
		}
		if matched && !coveredByDirectory(path, directories) {
			ids = append(ids, id)
		}
		processed++
		if progress != nil && processed%4096 == 0 {
			progress(processed)
		}
		if emit != nil && len(ids) > 0 && ((!emitted && (len(ids) >= 64 || time.Since(last) >= 50*time.Millisecond)) || len(ids) >= 262144 || time.Since(last) >= 200*time.Millisecond) {
			if err := emit(ids); err != nil {
				return nil, err
			}
			ids = make([]uint32, 0, 4096)
			emitted = true
			last = time.Now()
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if progress != nil {
		progress(processed)
	}
	if emit != nil && len(ids) > 0 {
		if err := emit(ids); err != nil {
			return nil, err
		}
		ids = nil
	}
	return ids, nil
}

func (store *sqliteList) matchingViewDirectories(ctx context.Context, query listSearch) (map[string]bool, error) {
	if !store.revealCovered {
		return nil, nil
	}
	if _, _, count := store.statistics(); count == 0 {
		return nil, nil
	}
	rows, err := store.work.QueryContext(ctx, `SELECT path,size,modified,nanos,payload FROM entries WHERE directory=1 AND matched=1 AND visible>=0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	directories := map[string]bool{}
	now := time.Now()
	for rows.Next() {
		var path string
		var size, seconds, nanos int64
		var payload []byte
		if err := rows.Scan(&path, &size, &seconds, &nanos, &payload); err != nil {
			return nil, err
		}
		file, err := decodeSQLiteEntry(path, size, seconds, nanos, payload)
		if err != nil {
			return nil, err
		}
		if query.matchesAt(file, now) {
			directories[path] = true
		}
	}
	return directories, rows.Err()
}
func (store *sqliteList) get(ctx context.Context, id uint32) (fileEntry, error) {
	store.mu.Lock()
	if element := store.cache[id]; element != nil {
		store.lru.MoveToFront(element)
		file := element.Value.(cachedSQLiteEntry).file
		store.mu.Unlock()
		return file, nil
	}
	store.mu.Unlock()
	var path string
	var size, seconds, nanos int64
	var data []byte
	if err := store.db.QueryRowContext(ctx, `SELECT path,size,modified,nanos,payload FROM entries WHERE id=? AND visible>=0`, id).Scan(&path, &size, &seconds, &nanos, &data); err != nil {
		return fileEntry{}, err
	}
	file, err := decodeSQLiteEntry(path, size, seconds, nanos, data)
	if err != nil {
		return file, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if old := store.cache[id]; old != nil {
		store.lru.Remove(old)
	}
	store.cache[id] = store.lru.PushFront(cachedSQLiteEntry{id, file})
	for store.lru.Len() > 512 {
		last := store.lru.Back()
		delete(store.cache, last.Value.(cachedSQLiteEntry).id)
		store.lru.Remove(last)
	}
	return file, nil
}

func (store *sqliteList) idForPath(ctx context.Context, path string) (uint32, error) {
	var id uint32
	condition := "visible=1"
	if store.revealCovered {
		condition = "matched=1 AND visible>=0"
	}
	err := store.db.QueryRowContext(ctx, `SELECT id FROM entries WHERE path=? AND `+condition, path).Scan(&id)
	return id, err
}
func (store *sqliteList) remove(ctx context.Context, path string) (uint32, fileEntry, error) {
	var id uint32
	var size, seconds, nanos int64
	var directory int
	var data []byte
	active := true
	err := store.db.QueryRowContext(ctx, `UPDATE entries SET visible=-1 WHERE path=? AND visible=1 RETURNING id,size,modified,nanos,directory,payload`, path).Scan(&id, &size, &seconds, &nanos, &directory, &data)
	if errors.Is(err, sql.ErrNoRows) {
		active = false
		// An older published view can still reference a child just covered by a
		// newly discovered parent. Its stable row remains a valid action target.
		err = store.db.QueryRowContext(ctx, `UPDATE entries SET visible=-1 WHERE path=? AND visible=0 RETURNING id,size,modified,nanos,directory,payload`, path).Scan(&id, &size, &seconds, &nanos, &directory, &data)
	}
	if err != nil {
		return 0, fileEntry{}, err
	}
	file, err := decodeSQLiteEntry(path, size, seconds, nanos, data)
	store.mu.Lock()
	if old := store.cache[id]; old != nil {
		store.lru.Remove(old)
		delete(store.cache, id)
	}
	if active || store.revealCovered {
		store.count--
		if active {
			store.bytes -= max(size, 0)
		}
		store.directories -= directory
	}
	store.mu.Unlock()
	return id, file, err
}

type sqliteSinkKey struct{}

func (ctxWriter *sqliteListWriter) invalidate(roots, paths []string) error {
	for _, root := range roots {
		prefix := root + string(os.PathSeparator)
		if _, err := ctxWriter.tx.Exec(`UPDATE entries SET matched=0,visible=0 WHERE visible>=0 AND (path=? OR (path>=? AND path<?))`, root, prefix, prefix+"\xff"); err != nil {
			return err
		}
	}
	for _, path := range paths {
		if _, err := ctxWriter.tx.Exec(`UPDATE entries SET matched=0,visible=0 WHERE visible>=0 AND path=?`, path); err != nil {
			return err
		}
	}
	return nil
}

func (store *sqliteList) collapseDirectories(ctx context.Context) error {
	_, _, dirs := store.statistics()
	if dirs == 0 {
		return nil
	}
	if _, err := store.work.ExecContext(ctx, `UPDATE entries SET visible=1 WHERE matched=1 AND visible>=0 AND visible<>1`); err != nil {
		return err
	}
	rows, err := store.work.QueryContext(ctx, `SELECT path FROM entries WHERE directory=1 AND size>=0 AND matched=1 AND visible>=0 ORDER BY path`)
	if err != nil {
		return err
	}
	var roots []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			rows.Close()
			return err
		}
		covered := len(roots) > 0 && pathWithinDirectory(path, roots[len(roots)-1])
		if !covered {
			roots = append(roots, path)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, root := range roots {
		prefix := root + string(os.PathSeparator)
		if _, err := store.work.ExecContext(ctx, `UPDATE entries SET visible=0 WHERE path>=? AND path<? AND visible>=0`, prefix, prefix+"\xff"); err != nil {
			return err
		}
	}
	return store.refreshStats(ctx)
}
func (store *sqliteList) Close() error {
	if store == nil {
		return nil
	}
	err := store.work.Close()
	err = errors.Join(err, store.db.Close())
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(store.path + suffix)
	}
	return err
}

func (store *sqliteList) restore(ctx context.Context, file fileEntry) (uint32, error) {
	var previous int
	_ = store.db.QueryRowContext(ctx, `SELECT visible FROM entries WHERE path=?`, file.path).Scan(&previous)
	data, err := encodeSQLiteEntry(file)
	if err != nil {
		return 0, err
	}
	key := makeFileSortKey(&file, nameAscending)
	var id uint32
	err = store.db.QueryRowContext(ctx, `INSERT INTO entries(path,size,modified,nanos,name_key,directory,payload) VALUES(?,?,?,?,?,?,?) ON CONFLICT(path) DO UPDATE SET size=excluded.size,modified=excluded.modified,nanos=excluded.nanos,name_key=excluded.name_key,directory=excluded.directory,payload=excluded.payload,visible=1,matched=1 RETURNING id`, file.path, file.size, file.modified.Unix(), file.modified.Nanosecond(), key.name, file.isDirectory(), data).Scan(&id)
	store.mu.Lock()
	if err == nil && previous != 1 {
		store.count++
		store.bytes += max(file.size, 0)
		if file.isDirectory() {
			store.directories++
		}
	}
	if cached := store.cache[id]; cached != nil {
		store.lru.Remove(cached)
		delete(store.cache, id)
	}
	store.mu.Unlock()
	return id, err
}
