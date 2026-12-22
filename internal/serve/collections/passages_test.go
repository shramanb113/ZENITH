package collections

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// windowed is an embedder with a small model window, so long documents and
// files are cut up without needing a model.
type windowed struct{}

func (windowed) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0, 0, 0}, nil }
func (w windowed) EmbedBatch(_ context.Context, ts []string) ([][]float32, error) {
	out := make([][]float32, len(ts))
	for i := range ts {
		out[i] = []float32{1, 0, 0, 0}
	}
	return out, nil
}
func (windowed) Dimensions() int          { return 4 }
func (windowed) CountTokens(s string) int { return len(strings.Fields(s)) }
func (windowed) TokenBudget() int         { return 32 }

func TestManager_AddFileQuota(t *testing.T) {
	ctx := context.Background()
	m, _ := newTestManager(t, func(c *Config) { c.Embedder = windowed{}; c.DefaultMaxDocs = 4 })
	if _, _, err := m.Create("c1", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(words int) string {
		p := filepath.Join(dir, "f.txt")
		if err := os.WriteFile(p, []byte(strings.Repeat("word ", words)), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	res, err := m.AddFile(ctx, "c1", write(60), zenith.FileID("f"))
	if err != nil || res.Upserted != 2 || res.DocCount != 2 || res.New != 2 {
		t.Fatalf("first add = %+v, %v", res, err)
	}
	if _, err := m.AddFile(ctx, "c1", write(300), zenith.FileID("f")); !errors.Is(err, ErrQuota) {
		t.Fatalf("over quota: %v", err)
	}
	info, err := m.Stat("c1")
	if err != nil || info.DocCount != 2 || !info.DocCountExact {
		t.Fatalf("after refusal %+v, %v", info, err)
	}
	// A shorter version gives its quota back.
	if res, err = m.AddFile(ctx, "c1", write(20), zenith.FileID("f")); err != nil || res.DocCount != 1 {
		t.Fatalf("shorter = %+v, %v", res, err)
	}
}

func TestManager_UpsertLongDocCountsOnce(t *testing.T) {
	ctx := context.Background()
	m, _ := newTestManager(t, func(c *Config) { c.Embedder = windowed{} })
	if _, _, err := m.Create("c1", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("word ", 300)
	for range 2 {
		res, err := m.Upsert(ctx, "c1", map[string]string{"d": long}, nil)
		if err != nil || res.DocCount != 1 {
			t.Fatalf("upsert = %+v, %v", res, err)
		}
	}
	got, err := m.GetDoc(ctx, "c1", "d")
	if err != nil || got != long {
		t.Fatalf("GetDoc returned %d bytes, %v", len(got), err)
	}
}
