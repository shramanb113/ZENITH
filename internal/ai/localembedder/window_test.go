//go:build cgo

package localembedder

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestWithWindow512(t *testing.T) {
	e, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	wide, err := e.WithWindow(512)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{127, 513} {
		if _, err := e.WithWindow(n); err == nil {
			t.Fatalf("WithWindow(%d) was accepted", n)
		}
	}
	if e.TokenBudget() != defaultWindow-2 || wide.TokenBudget() != 510 {
		t.Fatalf("budgets %d, %d", e.TokenBudget(), wide.TokenBudget())
	}

	ctx := context.Background()
	long := strings.Repeat("the engine stores every passage of a document. ", 45) // about 400 tokens
	if n := e.CountTokens(long); n < 300 || n > 500 {
		t.Fatalf("long text has %d tokens", n)
	}
	short := strings.Repeat("the engine stores every passage. ", 14)
	embed := func(m *Embedder, s string) []float32 {
		v, err := m.Embed(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if reflect.DeepEqual(embed(e, long), embed(wide, long)) {
		t.Fatal("a long text embeds the same under both windows")
	}
	if !reflect.DeepEqual(embed(e, short), embed(wide, short)) {
		t.Fatal("a short text embeds differently under a wider window")
	}
}

// A wider window reads more of a long text, so its cached vector must not be
// handed to the default one; texts that fit both share it.
func TestCacheIdentityForTellsWindowsApart(t *testing.T) {
	e, err := New()
	if err != nil {
		t.Skip(err)
	}
	wide, err := e.WithWindow(512)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("ledger ", 400)
	if e.CacheIdentityFor("ledger") != e.Name() || wide.CacheIdentityFor("ledger") != e.Name() {
		t.Error("a short text must share one cache entry")
	}
	if e.CacheIdentityFor(long) != e.Name() {
		t.Error("the default window keeps its cache entries")
	}
	if wide.CacheIdentityFor(long) == e.Name() {
		t.Error("a long text read whole must not share a cut vector")
	}
}
