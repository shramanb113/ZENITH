package zenith_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// closableCache is a persistent embedding cache that, like a real one, must not
// be written once its owner has closed it (which the owner does after DB.Close).
type closableCache struct {
	mu     sync.Mutex
	closed bool
	late   int // writes after close
}

func (c *closableCache) GetEmbedding([]byte) ([]float32, bool) { return nil, false }

func (c *closableCache) PutEmbedding([]byte, []float32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		c.late++
	}
	return nil
}

func TestCloseCancelsRemoteCallsInFlight(t *testing.T) {
	hangs := func(marker string) func(string) bool {
		return func(s string) bool { return strings.Contains(s, marker) }
	}
	search := func(db *zenith.DB) error {
		_, err := db.Search(context.Background(), "alpha zzquery")
		return err
	}
	retrieve := func(db *zenith.DB) error {
		_, err := db.Retrieve(context.Background(), "alpha zzquery", zenith.RetrieveOptions{})
		return err
	}
	add := func(db *zenith.DB) error { return db.Add(context.Background(), "b", "beta document") }
	// A passage longer than PassageWords is read sentence by sentence.
	long := "alpha " + strings.Repeat("The zzsentence committee met again on Tuesday. ", 40)

	for name, c := range map[string]struct {
		match func(string) bool
		call  func(*zenith.DB) error
	}{
		"search, query":         {isQuery, search},
		"search, calibration":   {isProbe, search},
		"retrieve, query":       {isQuery, retrieve},
		"retrieve, calibration": {isProbe, retrieve},
		"add":                   {hangs("beta"), add},
		"retrieve, sentences":   {hangs("zzsentence"), retrieve},
	} {
		t.Run(name, func(t *testing.T) {
			h := startHanging(t)
			remote, err := embedding.NewOllama(embedding.RemoteConfig{URL: h.url, Model: "my-model"})
			if err != nil {
				t.Fatal(err)
			}
			cached, err := embedding.NewCachingEmbedder(remote, 100)
			if err != nil {
				t.Fatal(err)
			}
			cache := &closableCache{}
			cached.SetPersistentCache(cache)
			db, err := zenith.Open(":memory:", zenith.WithEmbedder(cached), zenith.WithoutSentenceVectors())
			if err != nil {
				t.Fatal(err)
			}
			doc := "alpha document"
			if name == "retrieve, sentences" {
				doc = long
			}
			// Without sentence vectors the sentences are embedded by the search.
			if err := db.Add(context.Background(), "a", doc); err != nil {
				t.Fatal(err)
			}

			h.hang(c.match)
			done := make(chan error, 1)
			go func() { done <- c.call(db) }()
			h.waitHeld(t)
			if err := within(t, 5*time.Second, "Close", db.Close); err != nil {
				t.Fatal(err)
			}
			cache.mu.Lock()
			cache.closed = true
			cache.mu.Unlock()

			err = within(t, 5*time.Second, "the call", func() error { return <-done })
			if !errors.Is(err, zenith.ErrClosed) {
				t.Errorf("call returned %v, want ErrClosed", err)
			}
			h.free()
			time.Sleep(200 * time.Millisecond) // let anything left over finish
			cache.mu.Lock()
			defer cache.mu.Unlock()
			if cache.late != 0 {
				t.Errorf("%d cache writes after Close", cache.late)
			}
		})
	}
}

// A blank query must not leave a request running on its own behind the search.
func TestBlankRemoteQuerySendsNothing(t *testing.T) {
	h := startHanging(t)
	db := openWithOllama(t, ":memory:", h.url)
	defer db.Close()
	h.hang(func(string) bool { return true })
	if _, err := db.Search(context.Background(), "   ", zenith.WithoutRelevance()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.held:
		t.Error("the server was called")
	case <-time.After(time.Second):
	}
}
