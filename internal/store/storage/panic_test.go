package storage

import (
	"testing"
	"time"
)

// The idle close runs on a timer's goroutine.
func TestAPanicInTheIdleCloseDropsTheCache(t *testing.T) {
	c := &SharedEmbeddingCache{cache: &EmbeddingCache{}, timer: time.NewTimer(time.Hour)}
	c.closeIfIdle() // a cache with no store under it panics in Close
	if _, ok := c.GetEmbedding([]byte("k")); ok || c.cache != nil {
		t.Error("the broken cache is still in use")
	}
}
