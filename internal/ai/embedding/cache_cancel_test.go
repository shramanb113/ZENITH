package embedding

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// deafRemote ignores ctx: the answer that arrives just as the caller gives up.
type deafRemote struct{ started, release chan struct{} }

func (d deafRemote) wait() []float32 {
	d.started <- struct{}{}
	<-d.release
	return []float32{1, 2}
}
func (d deafRemote) Embed(context.Context, string) ([]float32, error)      { return d.wait(), nil }
func (d deafRemote) EmbedQuery(context.Context, string) ([]float32, error) { return d.wait(), nil }
func (d deafRemote) EmbedBatch(context.Context, []string) ([][]float32, error) {
	return nil, nil
}
func (d deafRemote) Dimensions() int { return 2 }
func (d deafRemote) IsRemote() bool  { return true }

type countingCache struct{ puts atomic.Int32 }

func (c *countingCache) GetEmbedding([]byte) ([]float32, bool) { return nil, false }
func (c *countingCache) PutEmbedding([]byte, []float32) error {
	c.puts.Add(1)
	return nil
}

// A caller that has given up may already have closed the persistent cache, so
// nothing may be written for it afterwards.
func TestNoCacheWriteAfterTheCallerGaveUp(t *testing.T) {
	d := deafRemote{started: make(chan struct{}, 2), release: make(chan struct{})}
	c, err := NewCachingEmbedder(d, 10)
	if err != nil {
		t.Fatal(err)
	}
	cache := &countingCache{}
	c.SetPersistentCache(cache)

	for name, call := range map[string]func(context.Context) error{
		"query":    func(ctx context.Context) error { _, err := c.EmbedQuery(ctx, "q"); return err },
		"document": func(ctx context.Context) error { _, err := c.Embed(ctx, "d"); return err },
	} {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- call(ctx) }()
		<-d.started
		cancel()
		if err := <-done; err == nil {
			t.Errorf("%s: no error after cancel", name)
		}
	}
	close(d.release)
	time.Sleep(200 * time.Millisecond)
	if n := cache.puts.Load(); n != 0 {
		t.Errorf("%d cache writes after the callers gave up", n)
	}
}
