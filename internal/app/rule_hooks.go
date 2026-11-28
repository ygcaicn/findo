package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type ruleHooks struct {
	BeforeTrash    *resolverSpec `json:"before_trash,omitempty"`
	AfterUndoTrash *resolverSpec `json:"after_undo_trash,omitempty"`
}

func (hooks ruleHooks) empty() bool { return hooks.BeforeTrash == nil && hooks.AfterUndoTrash == nil }
func (hooks ruleHooks) validate() error {
	for _, hook := range []*resolverSpec{hooks.BeforeTrash, hooks.AfterUndoTrash} {
		if hook != nil {
			if err := hook.validate(); err != nil {
				return fmt.Errorf("hook: %w", err)
			}
		}
	}
	return nil
}
func (hooks ruleHooks) setBase(base string) {
	for _, hook := range []*resolverSpec{hooks.BeforeTrash, hooks.AfterUndoTrash} {
		if hook != nil {
			hook.base = base
		}
	}
}

type ruleHookOrigin struct {
	Rule      string `json:"rule,omitempty"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	Namespace string `json:"namespace,omitempty"`
	Remote    bool   `json:"remote,omitempty"`
}

func bindRuleHookOrigins(presets []appPreset, origin ruleHookOrigin) {
	var bind func(*appPreset, string)
	bind = func(preset *appPreset, id string) {
		own := origin
		own.Rule = id
		preset.hookOrigin = own
		for _, local := range sortedChildIDs(preset.Children) {
			child := preset.Children[local]
			bind(&child, treeChildID(id, local))
			preset.Children[local] = child
		}
	}
	for i := range presets {
		bind(&presets[i], presets[i].ID)
	}
}

type ruleHookEngine struct{ rules map[string]ruleHookOrigin }

func newRuleHookEngine(configuration appConfiguration) *ruleHookEngine {
	engine := &ruleHookEngine{rules: map[string]ruleHookOrigin{}}
	for _, preset := range configuration.Presets {
		if !preset.Hooks.empty() {
			engine.rules[preset.ID] = preset.hookOrigin
		}
	}
	return engine
}

// Undo stores references to checked definitions, never executable argv copied
// from a journal. Remote hooks require the original approved package snapshot;
// local hooks require the original configuration file to remain unchanged.
type trashHookRecord struct {
	Rule    string          `json:"rule"`
	Origin  ruleHookOrigin  `json:"origin"`
	State   json.RawMessage `json:"state,omitempty"`
	Storage string          `json:"storage_dir"`
}

type ruleHookRequest struct {
	Matches   []treeMatch       `json:"matches,omitempty"`
	Version   int               `json:"version"`
	Operation string            `json:"operation"`
	Rule      string            `json:"rule"`
	Home      string            `json:"home"`
	Entry     resolverEntry     `json:"entry"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	TrashPath string            `json:"trash_path,omitempty"`
	State     json.RawMessage   `json:"state,omitempty"`
	Storage   string            `json:"storage_dir"`
}
type ruleHookResponse struct {
	Allow  *bool           `json:"allow,omitempty"`
	Reason string          `json:"reason,omitempty"`
	State  json.RawMessage `json:"state,omitempty"`
}

func (engine *ruleHookEngine) records(file fileEntry) []trashHookRecord {
	if engine == nil || len(engine.rules) == 0 {
		return nil
	}
	var records []trashHookRecord
	seen := map[string]bool{}
	for _, rule := range file.rules {
		if origin, ok := engine.rules[rule]; ok {
			definition := origin.Rule
			if definition == "" {
				definition = rule
			}
			identity := origin.Path + "\x00" + origin.SHA256 + "\x00" + definition
			if seen[identity] {
				continue
			}
			records = append(records, trashHookRecord{Rule: definition, Origin: origin})
			seen[identity] = true
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Rule < records[j].Rule })
	return records
}

func (record trashHookRecord) definition() (ruleHooks, error) {
	var data []byte
	path := record.Origin.Path
	if !rulePackDigestPattern.MatchString(record.Origin.SHA256) || !filepath.IsAbs(path) {
		return ruleHooks{}, fmt.Errorf("invalid hook origin")
	}
	if record.Origin.Remote {
		store, err := newRulePackStore()
		if err != nil {
			return ruleHooks{}, err
		}
		registry, err := store.readRegistry()
		if err != nil {
			return ruleHooks{}, err
		}
		for _, source := range registry.Sources {
			if source.ID != record.Origin.Namespace || !source.Trusted || registry.disabled(source.ID) {
				continue
			}
			for _, revision := range source.History {
				if revision.SHA256 != record.Origin.SHA256 || !revision.ResolversTrusted {
					continue
				}
				pack, file, err := store.readRevision(source.ID, revision)
				if err != nil {
					return ruleHooks{}, err
				}
				data, path = pack.Config, file
				break
			}
		}
		if data == nil {
			return ruleHooks{}, fmt.Errorf("hook snapshot is no longer subscribed, enabled, and approved")
		}
	} else {
		var err error
		data, err = os.ReadFile(path)
		if err != nil {
			return ruleHooks{}, err
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != record.Origin.SHA256 {
			return ruleHooks{}, fmt.Errorf("hook configuration changed; restore its original snapshot to run this hook")
		}
		var header map[string]any
		_ = yaml.Unmarshal(data, &header)
		if _, isPack := header["schema_version"]; isPack {
			pack, err := decodeRulePack(data)
			if err != nil {
				return ruleHooks{}, err
			}
			data = pack.Config
		}
	}
	return decodeTreeConfigForHooks(data, filepath.Dir(path), record.Origin.Namespace, record.Rule)
}

func runRuleHook(ctx context.Context, spec resolverSpec, operation string, record trashHookRecord, file fileEntry, trashPath string) (ruleHookResponse, error) {
	var response ruleHookResponse
	home, err := os.UserHomeDir()
	if err != nil {
		return response, err
	}
	kind := "file"
	if file.isDirectory() {
		kind = "directory"
	}
	if err := validateHookStorage(record.Storage); err != nil {
		return response, err
	}
	output, err := spec.runProgram(ctx, ruleHookRequest{Version: 1, Operation: operation, Rule: record.Rule, Home: home,
		Entry:    resolverEntry{Path: file.path, Name: file.name, Type: kind, Size: file.size},
		Metadata: file.presentation.metadata, TrashPath: trashPath, State: record.State, Storage: record.Storage, Matches: file.treeMatches})
	if err == nil {
		err = decodeStrictJSON(output, &response)
	}
	if err == nil && operation == "before_trash" {
		if response.Allow == nil {
			err = fmt.Errorf("before_trash must return an explicit allow boolean")
		} else if !*response.Allow {
			reason := safeText(response.Reason)
			if reason == "" {
				reason = "operation refused"
			}
			err = fmt.Errorf("%s", reason)
		}
	}
	if err == nil && operation == "after_undo_trash" && (response.Allow != nil || response.Reason != "" || response.State != nil) {
		err = fmt.Errorf("after_undo_trash must return an empty JSON object")
	}
	if err != nil {
		return response, fmt.Errorf("%s (%s): %w", operation, record.Rule, err)
	}
	return response, nil
}

func beforeTrashHooks(ctx context.Context, file fileEntry, records []trashHookRecord) ([]trashHookRecord, error) {
	var undo []trashHookRecord
	for _, record := range records {
		hooks, err := record.definition()
		if err != nil {
			return undo, fmt.Errorf("before_trash (%s): %w", record.Rule, err)
		}
		record.Storage, err = newHookStorage()
		if err != nil {
			return undo, err
		}
		undo = append(undo, record)
		if hooks.BeforeTrash != nil {
			response, err := runRuleHook(ctx, *hooks.BeforeTrash, "before_trash", record, file, "")
			if err != nil {
				return undo, err
			}
			record.State = response.State
		}
		undo[len(undo)-1] = record
	}
	return undo, nil
}

// Successful compensations are removed one at a time. Retrying u runs only
// remaining hooks and never repeats the completed filesystem restore.
func afterUndoTrashHooks(item *movedFile) error {
	file := item.entry
	for len(item.hooks) > 0 {
		if _, err := restoreParent(item.path); err != nil {
			return err
		}
		info, err := os.Lstat(item.path)
		if err != nil || !sameFileInfo(item.info, info) {
			return fmt.Errorf("restored entry changed before after_undo_trash: %s", item.path)
		}
		file.info, file.size = info, item.size
		index := len(item.hooks) - 1
		record := item.hooks[index]
		if hookCompleted(record) {
			item.hooks = item.hooks[:index]
			continue
		}
		hooks, err := record.definition()
		if err == nil && hooks.AfterUndoTrash != nil {
			_, err = runRuleHook(context.Background(), *hooks.AfterUndoTrash, "after_undo_trash", record, file, item.storedPath)
		}
		if err != nil {
			return hookStorageError(err, item.hooks)
		}
		if err := validateHookStorage(record.Storage); err != nil {
			return err
		}
		if err := atomicRulePackWrite(filepath.Join(record.Storage, ".findo-completed"), hookCompletion(record)); err != nil {
			return err
		}
		item.hooks = item.hooks[:index]
	}
	return nil
}

func hookCompletion(record trashHookRecord) []byte {
	return []byte(record.Rule + "\n" + record.Origin.SHA256 + "\n")
}

func hookCompleted(record trashHookRecord) bool {
	if validateHookStorage(record.Storage) != nil {
		return false
	}
	data, err := os.ReadFile(filepath.Join(record.Storage, ".findo-completed"))
	return err == nil && string(data) == string(hookCompletion(record))
}

// Completion is durable before the retry journal is committed. Storage is
// removed only after the old undo record can no longer be replayed.
func discardCompletedHookStorage(items []movedFile) {
	for _, item := range items {
		for _, record := range item.hooks {
			if hookCompleted(record) {
				removeHookStorage(record.Storage)
			}
		}
	}
}

func hookStorageRoot() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	root := filepath.Join(config, "findo", "hook-state")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

func newHookStorage() (string, error) {
	root, err := hookStorageRoot()
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(root, "entry-")
}

func validateHookStorage(path string) error {
	root, err := hookStorageRoot()
	if err != nil {
		return err
	}
	if filepath.Dir(path) != root || !strings.HasPrefix(filepath.Base(path), "entry-") {
		return fmt.Errorf("invalid hook storage directory: %s", path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("hook storage is not a real directory: %s", path)
	}
	return nil
}

func removeHookStorage(path string) {
	if validateHookStorage(path) == nil {
		_ = os.RemoveAll(path)
	}
}

func hookStorageError(err error, records []trashHookRecord) error {
	if len(records) == 0 {
		return err
	}
	var paths []string
	for _, record := range records {
		paths = append(paths, record.Storage)
	}
	return fmt.Errorf("%w; hook storage retained: %s", err, strings.Join(paths, ", "))
}
