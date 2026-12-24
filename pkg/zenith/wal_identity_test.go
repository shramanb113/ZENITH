package zenith

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// An index that crashed before its first checkpoint must still refuse a
// different model: its log holds the first model's vectors.
func TestLogRecoveryRefusesAnotherModel(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	db, err := Open(filepath.Join(src, "ckpt.db"), WithEmbedder(&fixedEmbedder{"model-a"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(ctx, "d1", "hello world"); err != nil {
		t.Fatal(err)
	}
	dir := copyDir(t, src) // crash before any checkpoint
	db.Close()

	path := filepath.Join(dir, "ckpt.db")
	other, err := Open(path, WithEmbedder(&fixedEmbedder{"model-b"}))
	if !errors.Is(err, ErrEmbedderMismatch) {
		if err == nil {
			other.Close()
		}
		t.Fatalf("Open with another model: %v", err)
	}
	same, err := Open(path, WithEmbedder(&fixedEmbedder{"model-a"}))
	if err != nil {
		t.Fatal(err)
	}
	defer same.Close()
	if n := same.engine.Count(); n != 1 {
		t.Fatalf("%d documents, want 1", n)
	}
}

type fixedEmbedder struct{ name string }

func (f *fixedEmbedder) Name() string    { return f.name }
func (f *fixedEmbedder) Dimensions() int { return 3 }
func (f *fixedEmbedder) Embed(context.Context, string) ([]float32, error) {
	return []float32{1, 0, 0}, nil
}
func (f *fixedEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{1, 0, 0}
	}
	return out, nil
}
