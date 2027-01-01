// Package storage holds the persistent embedding cache. Documents are made
// durable by pkg/zenith's write-ahead log (the wal subpackage).
package storage

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"sync/atomic"

	"github.com/cockroachdb/pebble"
)

// quietPebbleLogger silences Pebble's progress messages, which would otherwise
// print on every open. A Pebble-fatal error stays visible.
type quietPebbleLogger struct{}

func (quietPebbleLogger) Infof(format string, args ...interface{}) {}
func (quietPebbleLogger) Fatalf(format string, args ...interface{}) {
	log.Fatalf(format, args...)
}

// EmbeddingCache is a persistent key -> vector cache on its own Pebble store.
// It is a cache, never a source of truth: a lost or unreadable entry costs one
// re-embed, so writes skip the fsync and reads never fail, they miss.
type EmbeddingCache struct {
	db     *pebble.DB
	closed atomic.Bool
}

// OpenEmbeddingCache opens (creating if needed) a cache in dir.
func OpenEmbeddingCache(dir string) (*EmbeddingCache, error) {
	if dir == "" {
		return nil, errors.New("storage: embedding cache dir must not be empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("storage: create dir: %w", err)
	}
	db, err := pebble.Open(dir, &pebble.Options{Logger: quietPebbleLogger{}})
	if err != nil {
		return nil, fmt.Errorf("storage: pebble open embedding cache: %w", err)
	}
	return &EmbeddingCache{db: db}, nil
}

// GetEmbedding returns the cached vector for key; any problem is a miss.
func (c *EmbeddingCache) GetEmbedding(key []byte) ([]float32, bool) {
	if c.closed.Load() {
		return nil, false
	}
	raw, closer, err := c.db.Get(key)
	if err != nil {
		return nil, false
	}
	defer closer.Close()
	if len(raw) == 0 || len(raw)%4 != 0 {
		return nil, false
	}
	vec := make([]float32, len(raw)/4)
	for i := range vec {
		vec[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
	}
	return vec, true
}

// PutEmbedding stores vec under key without forcing it to disk.
func (c *EmbeddingCache) PutEmbedding(key []byte, vec []float32) error {
	if c.closed.Load() {
		return errors.New("storage: embedding cache is closed")
	}
	raw := make([]byte, len(vec)*4)
	for i, f := range vec {
		binary.LittleEndian.PutUint32(raw[i*4:i*4+4], math.Float32bits(f))
	}
	if err := c.db.Set(key, raw, pebble.NoSync); err != nil {
		return fmt.Errorf("storage: embedding cache set: %w", err)
	}
	return nil
}

// Close flushes and closes the cache.
func (c *EmbeddingCache) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	return c.db.Close()
}
