package zenith

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// A panic in a checkpoint, which runs on its own goroutine, closes the DB
// instead of ending the process, and the log still has every write.
func TestAPanicInABackgroundCheckpointClosesTheDB(t *testing.T) {
	for _, stage := range []string{"after-rotate", "after-flush"} {
		t.Run(stage, func(t *testing.T) {
			var fired atomic.Bool
			ckptTestHook = func(s string) {
				if s == stage && fired.CompareAndSwap(false, true) {
					panic("checkpoint " + s)
				}
			}
			defer func() { ckptTestHook = nil }()

			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "z.db")
			db, err := Open(path, WithBM25Only(), WithCheckpointInterval(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Add(ctx, "a", "the ledger"); err != nil {
				t.Fatal(err)
			}
			db.checkpointTick()
			db.ckptWG.Wait()

			if err := db.Add(ctx, "b", "more"); !errors.Is(err, ErrClosed) {
				t.Fatalf("Add after the panic: %v", err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = Open(path, WithBM25Only())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if text, ok, _ := db.Get("a"); !ok || text != "the ledger" {
				t.Errorf("the write is gone: %q %v", text, ok)
			}
		})
	}
}
