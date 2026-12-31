package collections

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// semantic is a model stand-in: hash vectors that are stored as a model's are.
type semantic struct{}

func (semantic) Embed(_ context.Context, text string) ([]float32, error) {
	v := []float32{1, 0, 0}
	for _, r := range text {
		v[1] += float32(r % 7)
		v[2] += float32(r % 3)
	}
	return v, nil
}

func (s semantic) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i], _ = s.Embed(ctx, t)
	}
	return out, nil
}

func (semantic) Dimensions() int { return 3 }

func TestManagerAddDirSearchableFirst(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	body := strings.Repeat("Payments are settled every Friday after the ledger has been checked twice by the office. ", 12)
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _ := newTestManager(t, func(c *Config) { c.Embedder = semantic{} })
	for _, id := range []string{"acme", "plain"} {
		if _, _, err := m.Create(id, CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// The same folder with the first pass only, to show the check below can fail.
	if _, err := m.AddDir(zenith.ContextWithoutSentenceVectors(context.Background()), "plain", dir); err != nil {
		t.Fatal(err)
	}
	p, err := m.acquire("plain")
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(p)
	if !p.db.LacksSentenceVectors(file) {
		t.Fatal("the first pass made sentence vectors")
	}
	rep, err := m.AddDirSearchableFirst(context.Background(), "acme", dir)
	if err != nil || rep.Added != 1 {
		t.Fatal(fmt.Sprint(rep, err))
	}
	m.Wait()
	e, err := m.acquire("acme")
	if err != nil {
		t.Fatal(err)
	}
	defer m.release(e)
	if e.db.Count() == 0 || e.db.LacksSentenceVectors(file) {
		t.Fatal("sentence vectors were not added in the background")
	}
}
