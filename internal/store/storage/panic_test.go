package storage

import (
	"testing"
	"time"
)

// The idle close runs on a timer's goroutine.
func TestAPanicInTheIdleCloseDropsTheCache(t *testing.T) {
	cache, err := OpenEmbeddingCache(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Closed behind the cache's back, the store panics on the second Close. A
	// real fault (a nil pointer) is not used: recovering one
	// can crash Go on some Windows CPUs (golang/go#81238).
	if err := cache.db.Close(); err != nil {
		t.Fatal(err)
	}
	c := &SharedEmbeddingCache{cache: cache, timer: time.NewTimer(time.Hour)}
	c.closeIfIdle()
	if _, ok := c.GetEmbedding([]byte("k")); ok || c.cache != nil {
		t.Error("the broken cache is still in use")
	}
}
