package sidecar

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// windowed is an embedder with a small model window, so a long document is cut
// into parts without needing a model.
type windowed struct{}

func (windowed) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0, 0, 0}, nil }
func (windowed) EmbedBatch(_ context.Context, ts []string) ([][]float32, error) {
	out := make([][]float32, len(ts))
	for i := range ts {
		out[i] = []float32{1, 0, 0, 0}
	}
	return out, nil
}
func (windowed) Dimensions() int          { return 4 }
func (windowed) CountTokens(s string) int { return len(strings.Fields(s)) }
func (windowed) TokenBudget() int         { return 32 }

func TestPutLongDoc_GetReturnsWhole(t *testing.T) {
	mgr, err := collections.New(collections.Config{Root: t.TempDir(), Embedder: windowed{}})
	if err != nil {
		t.Fatalf("collections.New: %v", err)
	}
	t.Cleanup(func() { _ = mgr.CloseAll() })
	_, ts, _, _ := newTest(t, func(c *Config) { c.Collections = mgr })

	_, made := do(t, ts, "POST", "/v1/collections", map[string]any{"id": "a"}, nil)
	hdr := map[string]string{"X-Zenith-Key": made["key"].(string)}

	var b strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "word%d\n", i)
	}
	text := b.String()
	put := map[string]any{"docs": []map[string]any{{"id": "long", "text": text}}}
	if resp, body := do(t, ts, "PUT", "/v1/collections/a/docs", put, hdr); resp.StatusCode != 200 {
		t.Fatalf("put: %d %v", resp.StatusCode, body)
	}

	var parts int
	err = mgr.With(context.Background(), "a", func(db *zenith.DB) error {
		parts = db.Passages("long")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if parts < 2 {
		t.Fatalf("Passages = %d, want the document stored in several parts", parts)
	}

	resp, body := do(t, ts, "GET", "/v1/collections/a/docs/long", nil, hdr)
	if resp.StatusCode != 200 || body["text"] != text {
		t.Fatalf("get = %d, %d bytes back of %d", resp.StatusCode, len(fmt.Sprint(body["text"])), len(text))
	}
}
