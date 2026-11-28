package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These programs touch only the temporary entries supplied by each test.
func TestRuleHookProcess(t *testing.T) {
	index := -1
	for i, arg := range os.Args {
		if arg == "--findo-hook-helper" {
			index = i
			break
		}
	}
	if index < 0 {
		return
	}
	var request ruleHookRequest
	if err := json.NewDecoder(os.Stdin).Decode(&request); err != nil || request.Version != 1 {
		os.Exit(2)
	}
	mode := os.Args[index+1]
	if mode == "timeout" {
		time.Sleep(time.Second)
		os.Exit(0)
	}
	if mode == "deny" {
		fmt.Print(`{"allow":false,"reason":"app is running"}`)
		os.Exit(0)
	}
	if mode == "invalid" {
		fmt.Print(`{}`)
		os.Exit(0)
	}
	if mode == "fail" {
		fmt.Fprint(os.Stderr, "hook failed")
		os.Exit(3)
	}
	if mode == "replace" {
		_ = os.Rename(request.Entry.Path, request.Entry.Path+".old")
		_ = os.WriteFile(request.Entry.Path, []byte("replacement"), 0600)
		fmt.Print(`{"allow":true}`)
		os.Exit(0)
	}
	if _, err := os.Stat(request.Entry.Path); err != nil {
		os.Exit(4)
	}
	backup := filepath.Join(request.Storage, "backup")
	if request.Operation == "before_trash" {
		data, err := os.ReadFile(request.Entry.Path + ".extra")
		if err != nil {
			os.Exit(5)
		}
		if err := os.WriteFile(backup, data, 0600); err != nil {
			os.Exit(6)
		}
		if err := os.Remove(request.Entry.Path + ".extra"); err != nil {
			os.Exit(7)
		}
		fmt.Print(`{"allow":true,"state":{"saved":true}}`)
	} else {
		if !bytes.Contains(request.State, []byte(`"saved":true`)) || request.TrashPath == "" {
			os.Exit(8)
		}
		if mode == "retry" {
			marker := filepath.Join(request.Storage, "retry")
			if _, err := os.Stat(marker); os.IsNotExist(err) {
				_ = os.WriteFile(marker, []byte("once"), 0600)
				os.Exit(9)
			}
		}
		data, err := os.ReadFile(backup)
		if err != nil {
			os.Exit(10)
		}
		file, err := os.OpenFile(request.Entry.Path+".extra", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			os.Exit(11)
		}
		_, _ = file.Write(data)
		_ = file.Close()
		fmt.Print(`{}`)
	}
	os.Exit(0)
}

func hookHelper(t *testing.T, mode string) resolverSpec {
	t.Helper()
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return resolverSpec{Command: []string{executable, "-test.run=^TestRuleHookProcess$", "--", "--findo-hook-helper", mode}}
}

func hookFixture(t *testing.T, mode string, count int) (options, []fileEntry) {
	t.Helper()
	store := ruleStoreFixture(t)
	home, _ := os.UserHomeDir()
	root := filepath.Join(home, "files")
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("%d.bin", i)
		writeFixture(t, root, name, "primary")
		writeFixture(t, root, name+".extra", fmt.Sprintf("extra %d", i))
	}
	before, after := hookHelper(t, mode), hookHelper(t, "normal")
	if mode == "timeout" {
		before.TimeoutMS = 20
	}
	if mode == "retry" {
		before, after = hookHelper(t, "normal"), hookHelper(t, "retry")
	}
	document := configDocument{Version: 1, Rules: map[string]appPreset{"cache": {
		Sources: []sourceSpec{{Roots: rootSpec{Paths: []string{root}}, Select: sourceSelection{Files: "name:*.bin"}}},
		Hooks:   ruleHooks{BeforeTrash: &before, AfterUndoTrash: &after},
	}}}
	data, _ := json.Marshal(document)
	config := configFixture(t, home, "rules.json", string(data))
	opts, result := scanQueryOptions(t, root, "--rules-file", config, "-q", "rule:cache")
	if len(result.files) != count {
		t.Fatal("unexpected hook fixture", result)
	}
	if err := store.runCommand(context.Background(), []string{"list", "--rules-file", config}, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, file := range result.files {
		if _, err := os.Stat(file.path + ".extra"); err != nil {
			t.Fatal("scan or rule listing executed a hook", err)
		}
	}
	return opts, result.files
}

func fakeHookTrash(t *testing.T) func([]string) trashResult {
	t.Helper()
	directory := t.TempDir()
	return func(paths []string) trashResult {
		result := trashResult{trashPaths: map[string]string{}}
		for _, path := range paths {
			stored := filepath.Join(directory, filepath.Base(path))
			if err := os.Rename(path, stored); err != nil {
				t.Fatal(err)
			}
			result.removed = append(result.removed, path)
			result.trashPaths[path] = stored
		}
		return result
	}
}

func fakeHookRestore(t *testing.T) func([]movedFile) restoreResult {
	t.Helper()
	return func(items []movedFile) restoreResult {
		var result restoreResult
		for _, item := range items {
			if err := os.Rename(item.storedPath, item.path); err != nil {
				t.Fatal(err)
			}
			file := item.entry
			file.info, _ = os.Lstat(item.path)
			result.items = append(result.items, item)
			result.restored = append(result.restored, file)
		}
		return result
	}
}

func journalHookItems(t *testing.T, items []movedFile) []movedFile {
	t.Helper()
	journal, err := newUndoJournal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer journal.close()
	if err := journal.append(items); err != nil {
		t.Fatal(err)
	}
	if err := journal.finish(); err != nil {
		t.Fatal(err)
	}
	var loaded []movedFile
	if err := journal.batches(func(batch []movedFile) { loaded = append(loaded, batch...) }); err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestRuleHooksStorageSurvivesJournalAndIsIsolated(t *testing.T) {
	opts, files := hookFixture(t, "normal", 2)
	deleted := trashFiles(files, opts.hooks, fakeHookTrash(t))
	if len(deleted.items) != 2 || len(deleted.failures) != 0 {
		t.Fatal(deleted)
	}
	first, second := deleted.items[0].hooks[0].Storage, deleted.items[1].hooks[0].Storage
	if first == second {
		t.Fatal("different entries shared hook storage")
	}
	for _, item := range deleted.items {
		if _, err := os.Stat(item.path + ".extra"); !os.IsNotExist(err) {
			t.Fatal("before_trash did not perform additional cleanup")
		}
		info, err := os.Stat(item.hooks[0].Storage)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatal("hook storage must be private", info, err)
		}
	}
	restored := restoreFilesUsing(journalHookItems(t, deleted.items), fakeHookRestore(t))
	if len(restored.items) != 2 || len(restored.failures) != 0 || restored.hooksCompleted != 2 {
		t.Fatal(restored)
	}
	discardCompletedHookStorage(deleted.items)
	for _, item := range deleted.items {
		data, err := os.ReadFile(item.path + ".extra")
		if err != nil || string(data) != "extra "+strings.TrimSuffix(filepath.Base(item.path), ".bin") {
			t.Fatal("after_undo_trash did not read its original storage", string(data), err)
		}
		if _, err := os.Stat(item.hooks[0].Storage); !os.IsNotExist(err) {
			t.Fatal("successful undo kept hook storage", err)
		}
	}
}

func TestBeforeTrashRefusalFailureAndReplacementKeepTarget(t *testing.T) {
	for _, mode := range []string{"deny", "invalid", "fail", "replace", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			opts, files := hookFixture(t, mode, 1)
			result := trashFiles(files, opts.hooks, func([]string) trashResult {
				t.Fatal("native Trash ran after a failed hook or replaced file")
				return trashResult{}
			})
			if len(result.failures) != 1 || len(result.removed) != 0 {
				t.Fatal(result)
			}
			if _, err := os.Stat(files[0].path); err != nil {
				t.Fatal("refused target disappeared", err)
			}
		})
	}
}

func TestRemoteHooksRequireExecutionConsent(t *testing.T) {
	for _, name := range []string{"before_trash", "after_undo_trash"} {
		t.Run(name, func(t *testing.T) {
			store := ruleStoreFixture(t)
			var pack rulePack
			_ = json.Unmarshal(executableRulePackFixture(t, "remote", "1.0.0", nil, nil), &pack)
			var config configDocument
			_ = json.Unmarshal(pack.Config, &config)
			rule := config.Rules["cache"]
			hook := hookHelper(t, "deny")
			if name == "before_trash" {
				rule.Hooks.BeforeTrash = &hook
			} else {
				rule.Hooks.AfterUndoTrash = &hook
			}
			config.Rules["cache"] = rule
			pack.Config, _ = json.Marshal(config)
			data, _ := json.Marshal(pack)
			output, err := seedExecutableRulePack(t, store, data, "y\nn\n")
			if err == nil || strings.Count(output, "[y/N]") != 2 || !strings.Contains(output, "hooks."+name) {
				t.Fatal("hook-only package bypassed execution consent", err, output)
			}
			if _, err := seedExecutableRulePack(t, store, data, "y\ny\n"); err != nil {
				t.Fatal(err)
			}
			configuration, err := loadConfiguration(nil)
			if err != nil {
				t.Fatal(err)
			}
			records := newRuleHookEngine(configuration).records(fileEntry{rules: []string{"cache@remote"}})
			if len(records) != 1 {
				t.Fatal("approved remote hook not loaded", records)
			}
			if _, err := records[0].definition(); err != nil {
				t.Fatal("approved snapshot unavailable", err)
			}
			registry, _ := store.readRegistry()
			registry.Sources[0].Current.ResolversTrusted = false
			registry.Sources[0].History[0].ResolversTrusted = false
			encoded, _ := json.Marshal(registry)
			if err := atomicRulePackWrite(store.registryPath(), encoded); err != nil {
				t.Fatal(err)
			}
			if _, err := records[0].definition(); err == nil {
				t.Fatal("hook ran on stale in-memory execution consent")
			}
		})
	}
}

func TestExpiringUndoHistoryRemovesManagedHookStorage(t *testing.T) {
	_ = ruleStoreFixture(t)
	storage, err := newHookStorage()
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, storage, "backup", "temporary recovery data")
	m := fixtureModel(t)
	m.pushUndo([]movedFile{{path: "old", hooks: []trashHookRecord{{Storage: storage}}}})
	for i := 0; i < maxUndoSteps; i++ {
		m.pushUndo([]movedFile{{path: fmt.Sprint(i)}})
	}
	if _, err := os.Stat(storage); !os.IsNotExist(err) {
		t.Fatal("expired undo state leaked hook storage", err)
	}
}

func TestAfterUndoHookRetryDoesNotRestoreOrCountTwice(t *testing.T) {
	opts, files := hookFixture(t, "retry", 1)
	deleted := trashFiles(files, opts.hooks, fakeHookTrash(t))
	first := restoreFilesUsing(deleted.items, fakeHookRestore(t))
	if len(first.items) != 1 || len(first.failures) != 1 || !first.failures[0].item.hookPending {
		t.Fatal(first)
	}
	pending := first.failures[0].item
	if _, err := os.Stat(pending.hooks[0].Storage); err != nil {
		t.Fatal("failed compensation lost storage", err)
	}
	retry := restoreFilesUsing(journalHookItems(t, []movedFile{pending}), func([]movedFile) restoreResult {
		t.Fatal("hook retry repeated native restore")
		return restoreResult{}
	})
	if len(retry.items) != 0 || len(retry.failures) != 0 || retry.hooksCompleted != 1 {
		t.Fatal(retry)
	}
	m := fixtureModel(t)
	m.applyRestoreResult(retry)
	if _, err := os.Stat(pending.hooks[0].Storage); !os.IsNotExist(err) {
		t.Fatal("completed hook retry leaked storage", err)
	}
}

func TestCompletedHookCheckpointSurvivesOldJournalReplay(t *testing.T) {
	opts, files := hookFixture(t, "normal", 1)
	deleted := trashFiles(files, opts.hooks, fakeHookTrash(t))
	original := journalHookItems(t, deleted.items)
	first := restoreFilesUsing(original, fakeHookRestore(t))
	if len(first.failures) != 0 || !hookCompleted(original[0].hooks[0]) {
		t.Fatal("hook completion was not checkpointed", first)
	}
	// Replaying an old record after a crash must not rerun the successful
	// hook, whose exclusive sidecar restore would otherwise fail.
	retry := restoreFilesUsing(original, func([]movedFile) restoreResult {
		t.Fatal("old journal replay repeated native restore")
		return restoreResult{}
	})
	if len(retry.failures) != 0 || retry.hooksCompleted != 1 {
		t.Fatal("old journal replay repeated a successful hook", retry)
	}
	discardCompletedHookStorage(original)
}

func TestChangedHookConfigurationKeepsPendingStorage(t *testing.T) {
	opts, files := hookFixture(t, "normal", 1)
	deleted := trashFiles(files, opts.hooks, fakeHookTrash(t))
	record := deleted.items[0].hooks[0]
	if err := os.WriteFile(record.Origin.Path, []byte("version: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result := restoreFilesUsing(deleted.items, fakeHookRestore(t))
	if len(result.items) != 1 || len(result.failures) != 1 || !strings.Contains(result.failures[0].err.Error(), "configuration changed") {
		t.Fatal("undo used a changed hook definition", result)
	}
	if _, err := os.Stat(record.Storage); err != nil {
		t.Fatal("blocked hook lost original backup", err)
	}
}

func TestHookStorageRejectsSymlinksAndUnmanagedDirectories(t *testing.T) {
	_ = ruleStoreFixture(t)
	storage, err := newHookStorage()
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	writeFixture(t, outside, "keep", "safe")
	if err := os.Remove(storage); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, storage); err != nil {
		t.Fatal(err)
	}
	if validateHookStorage(storage) == nil || validateHookStorage(outside) == nil {
		t.Fatal("unmanaged or linked storage accepted")
	}
	removeHookStorage(storage)
	removeHookStorage(outside)
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatal("hook storage cleanup escaped its managed root", err)
	}
}
