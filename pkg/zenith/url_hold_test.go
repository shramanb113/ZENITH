package zenith

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// The lock on a copy is the one index files are held by, so another process is
// held off too.
func TestLockCopy_HeldUntilReleasedOrCancelled(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "host", "repo")
	release, err := lockCopy(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := lockCopy(ctx, dir); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second holder: %v", err)
	}
	time.AfterFunc(50*time.Millisecond, release)
	again, err := lockCopy(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestSearch_HugeLimitWithRelevanceFloor(t *testing.T) {
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := range 60 {
		if err := db.Add(context.Background(), string(rune('A'+i)), "kettle water"); err != nil {
			t.Fatal(err)
		}
	}
	all, err := db.Search(context.Background(), "kettle", Limit(100), MinRelevance(0.01))
	if err != nil {
		t.Fatal(err)
	}
	huge, err := db.Search(context.Background(), "kettle", Limit(1<<62+1), MinRelevance(0.01))
	if err != nil || len(huge) != len(all) || len(all) != 60 {
		t.Fatalf("%d results under a huge limit, %d under 100: %v", len(huge), len(all), err)
	}
}
