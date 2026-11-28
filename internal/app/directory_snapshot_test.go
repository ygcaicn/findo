package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectorySnapshotMatchesFreshMeasurementAcrossChanges(t *testing.T) {
	root := incrementalRoot(t)
	file := writeFixture(t, root, "nested/file.bin", "x")
	external := writeFixture(t, t.TempDir(), "outside.bin", "outside contents")
	session, _ := newDirectoryMeasurements(context.Background(), nil, nil)
	check := func() {
		t.Helper()
		size, modified, err := session.measure(context.Background(), root)
		wantSize, wantModified, wantErr := measureDirectory(context.Background(), root)
		if err != nil || wantErr != nil || size != wantSize || !modified.Equal(wantModified) {
			t.Fatalf("cached measurement differs: size=%d want=%d time=%v want=%v err=%v/%v", size, wantSize, modified, wantModified, err, wantErr)
		}
	}
	update := func(changes fileChanges) {
		t.Helper()
		var err error
		session, err = newDirectoryMeasurements(context.Background(), session.roots, &changes)
		if err != nil {
			t.Fatal(err)
		}
		check()
	}
	check()
	writeFixture(t, root, "nested/file.bin", "updated")
	update(fileChanges{Paths: []string{file.path}})
	writeFixture(t, root, "new/deep/data.bin", "new")
	directory := filepath.Join(root, "new")
	update(fileChanges{Paths: []string{directory}, Flags: map[string]uint32{directory: watchIsDir | watchCreated}})
	renamed := filepath.Join(root, "renamed")
	if err := os.Rename(directory, renamed); err != nil {
		t.Fatal(err)
	}
	update(fileChanges{Paths: []string{directory, renamed}, Flags: map[string]uint32{directory: watchIsDir | watchRenamed, renamed: watchIsDir | watchRenamed}})
	if err := os.Remove(file.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external.path, file.path); err != nil {
		t.Fatal(err)
	}
	update(fileChanges{Paths: []string{file.path}})
	if err := os.RemoveAll(renamed); err != nil {
		t.Fatal(err)
	}
	update(fileChanges{Paths: []string{renamed}, Flags: map[string]uint32{renamed: watchIsDir | watchRemoved}})
}

func TestFailedDirectorySnapshotRefreshKeepsPreviousTree(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission checks")
	}
	root := incrementalRoot(t)
	changed := writeFixture(t, root, "changed.bin", "x")
	blocked := writeFixture(t, root, "private/blocked.bin", "xx")
	session, _ := newDirectoryMeasurements(context.Background(), nil, nil)
	if _, _, err := session.measure(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	original := session.roots[root]
	writeFixture(t, root, "changed.bin", "updated contents")
	private := filepath.Dir(blocked.path)
	if err := os.Chmod(private, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(private, 0o700) })
	changes := fileChanges{Paths: []string{changed.path, blocked.path}}
	if _, err := newDirectoryMeasurements(context.Background(), session.roots, &changes); err == nil {
		t.Fatal("expected a failed refresh")
	}
	if original.size != 3 || session.roots[root] != original || original.children["changed.bin"].size != 1 {
		t.Fatal("failed refresh mutated the last successful snapshot")
	}
}
