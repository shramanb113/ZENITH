package zenith

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A read-only open must not delete anything: an unlisted segment or manifest
// temp file may be the one a live writer is in the middle of committing.
func TestReadOnlyOpenDeletesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	db, err := Open(path, WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(context.Background(), "d1", "hello world"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	stray := []string{path + ".seg-000099", path + ".tmp"}
	for _, f := range stray {
		if err := os.WriteFile(f, []byte("in progress"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ro, err := Open(path, WithBM25Only(), WithReadOnly())
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	for _, f := range stray {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("read-only open removed %s: %v", filepath.Base(f), err)
		}
	}
}

// On Windows a reader holding the manifest open makes the writer's rename fail;
// the writer must wait for it.
func TestCheckpointWaitsForManifestReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	db, err := Open(path, WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	add := func(id string) {
		if err := db.Add(ctx, id, "hello world "+id); err != nil {
			t.Fatal(err)
		}
	}
	add("d1")
	if err := db.ckptNow(); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(200 * time.Millisecond)
		f.Close()
		close(released)
	}()
	add("d2")
	err = db.ckptNow()
	<-released
	if err != nil {
		t.Fatalf("checkpoint while a reader holds the manifest: %v", err)
	}
}

func (db *DB) ckptNow() error {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.checkpointSyncLocked()
}
