package capi

import (
	"sync"

	"github.com/shramanb113/ZENITH/internal/store/storage"
)

var (
	cacheMu sync.Mutex
	caches  = map[string]*storage.SharedEmbeddingCache{}
)

// vectorCache is the on-disk vector cache the CLI uses, one handle per
// directory for the whole host process. It is released when an index closes,
// so that a program that exits afterwards keeps what it wrote.
func vectorCache() *storage.SharedEmbeddingCache {
	dir := storage.DefaultEmbeddingCacheDir()
	cacheMu.Lock()
	defer cacheMu.Unlock()
	c := caches[dir]
	if c == nil {
		c = storage.NewSharedEmbeddingCache(dir)
		caches[dir] = c
	}
	return c
}
