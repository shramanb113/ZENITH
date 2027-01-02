package storage

import (
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/shramanb113/ZENITH/internal/panics"
)

// DefaultEmbeddingCacheDir is the per-user vector cache that the CLI, the
// servers and the SDKs share.
func DefaultEmbeddingCacheDir() string {
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "zenith", "embcache")
	}
	return filepath.Join(os.TempDir(), "zenith-embcache")
}

// SharedEmbeddingCache is an EmbeddingCache that several processes take turns
// with. Pebble lets one process at a time open a directory, so the store is
// opened on first use and closed again once idle. While another process has
// it, every lookup misses and every write is dropped, without waiting.
type SharedEmbeddingCache struct {
	dir   string
	idle  time.Duration // closed after this long unused
	retry time.Duration // how long a failed open is not tried again

	mu      sync.Mutex
	cache   *EmbeddingCache // nil when not held
	timer   *time.Timer
	used    time.Time
	blocked time.Time // no open before this
	closed  bool
}

// NewSharedEmbeddingCache returns a cache in dir. It opens nothing yet.
func NewSharedEmbeddingCache(dir string) *SharedEmbeddingCache {
	return &SharedEmbeddingCache{dir: dir, idle: 2 * time.Second, retry: time.Second}
}

// held returns the open store, or nil. c.mu must be held.
func (c *SharedEmbeddingCache) held() *EmbeddingCache {
	if c.closed {
		return nil
	}
	c.used = time.Now()
	if c.cache != nil {
		return c.cache
	}
	if c.used.Before(c.blocked) {
		return nil
	}
	cache, err := OpenEmbeddingCache(c.dir)
	if err != nil {
		slog.Debug("embedding cache unavailable; continuing without it", "error", err)
		c.blocked = c.used.Add(c.retry)
		return nil
	}
	c.cache = cache
	c.timer = time.AfterFunc(c.idle, c.closeIfIdle)
	return cache
}

func (c *SharedEmbeddingCache) closeIfIdle() {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A cache only saves work: if closing it fails this badly, do without it.
	defer panics.Recover("embedding cache: idle close", func(error) { c.cache, c.closed = nil, true })
	if c.cache == nil {
		return
	}
	if left := c.idle - time.Since(c.used); left > 0 {
		c.timer.Reset(left)
		return
	}
	c.release()
}

// release closes the store. c.mu must be held.
func (c *SharedEmbeddingCache) release() error {
	if c.cache == nil {
		return nil
	}
	c.timer.Stop()
	err := c.cache.Close()
	c.cache = nil
	return err
}

// GetEmbedding returns the cached vector for key; any problem is a miss.
func (c *SharedEmbeddingCache) GetEmbedding(key []byte) ([]float32, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cache := c.held(); cache != nil {
		return cache.GetEmbedding(key)
	}
	return nil, false
}

// PutEmbedding stores vec under key, or drops it if the store cannot be had.
func (c *SharedEmbeddingCache) PutEmbedding(key []byte, vec []float32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cache := c.held(); cache != nil {
		return cache.PutEmbedding(key, vec)
	}
	return nil
}

// Release writes out and lets go of the store now; the next use opens it again.
func (c *SharedEmbeddingCache) Release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.release(); err != nil {
		slog.Warn("embedding cache: close failed", "error", err)
	}
}

// Close releases the store for good.
func (c *SharedEmbeddingCache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return c.release()
}
