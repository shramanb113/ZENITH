package storage

import (
	"path/filepath"
	"testing"
)

// A cached embedding survives a restart, and an unknown key is a plain miss.
func TestEmbeddingCache_PersistsAcrossReopen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "embcache")
	c, err := OpenEmbeddingCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.GetEmbedding([]byte("k")); ok {
		t.Fatal("empty cache reported a hit")
	}
	if err := c.PutEmbedding([]byte("k"), []float32{1, -2.5, 3}); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}

	c, err = OpenEmbeddingCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	got, ok := c.GetEmbedding([]byte("k"))
	if !ok || len(got) != 3 || got[0] != 1 || got[1] != -2.5 || got[2] != 3 {
		t.Fatalf("after reopen got %v, %v", got, ok)
	}
	if _, ok := c.GetEmbedding([]byte("other")); ok {
		t.Fatal("unknown key reported a hit")
	}
}

func TestEmbeddingCache_Overwrite(t *testing.T) {
	c, err := OpenEmbeddingCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, vec := range [][]float32{{1, 2, 3}, {9, 9}} {
		if err := c.PutEmbedding([]byte("k"), vec); err != nil {
			t.Fatal(err)
		}
	}
	if got, ok := c.GetEmbedding([]byte("k")); !ok || len(got) != 2 || got[0] != 9 {
		t.Errorf("got %v, ok=%v, want [9 9], true", got, ok)
	}
}

// A closed cache misses and refuses writes; it does not panic.
func TestEmbeddingCache_AfterClose(t *testing.T) {
	c, err := OpenEmbeddingCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.GetEmbedding([]byte("k")); ok {
		t.Error("hit after Close")
	}
	if err := c.PutEmbedding([]byte("k"), []float32{1}); err == nil {
		t.Error("write accepted after Close")
	}
}
