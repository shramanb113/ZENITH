package index

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
)

func TestLongQueryWordIsCheap(t *testing.T) {
	ctx := context.Background()
	e := newTestEngine()
	defer e.Close()
	if err := e.AddDoc(ctx, BatchDoc{ID: "d1", Text: "hello world"}); err != nil {
		t.Fatal(err)
	}
	word := strings.Repeat("abcdefghij", 3000) // 30,000 bytes, one word
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := e.Search(ctx, "hello "+word); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.ExplainFiltered(ctx, word, nil); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 100 {
		t.Fatalf("one long word allocated %d MB", got)
	}
}

func TestOversizedQueryIsRefused(t *testing.T) {
	ctx := context.Background()
	e := newTestEngine()
	defer e.Close()
	q := strings.Repeat("a", MaxQueryBytes+1)
	if _, err := e.Search(ctx, q); !errors.Is(err, ErrQueryTooLong) {
		t.Errorf("Search: %v", err)
	}
	if _, _, err := e.ExplainFiltered(ctx, q, nil); !errors.Is(err, ErrQueryTooLong) {
		t.Errorf("ExplainFiltered: %v", err)
	}
	if _, _, err := e.ExplainIDs(ctx, q, []string{"d1"}, nil); !errors.Is(err, ErrQueryTooLong) {
		t.Errorf("ExplainIDs: %v", err)
	}
}
