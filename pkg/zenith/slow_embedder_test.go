package zenith

import (
	"context"
	"testing"
	"time"
)

type stuckEmbedder struct {
	fixedEmbedder
	stuck, release chan struct{}
}

func (s *stuckEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if text == "hang" {
		close(s.stuck)
		<-s.release
	}
	return s.fixedEmbedder.Embed(ctx, text)
}

// One slow query embedding from a caller's own model must not hold the lock:
// writes, reads and other searches go on.
func TestSlowCustomEmbedderBlocksOnlyItsSearch(t *testing.T) {
	ctx := context.Background()
	emb := &stuckEmbedder{fixedEmbedder{"slow"}, make(chan struct{}), make(chan struct{})}
	db, err := Open(":memory:", WithEmbedder(emb))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Add(ctx, "d1", "hello world"); err != nil {
		t.Fatal(err)
	}
	hung := make(chan error, 1)
	go func() { _, err := db.Search(ctx, "hang"); hung <- err }()
	<-emb.stuck

	others := make(chan error, 1)
	go func() {
		if err := db.Add(ctx, "d2", "another one"); err != nil {
			others <- err
			return
		}
		if _, _, err := db.Get("d2"); err != nil {
			others <- err
			return
		}
		_, err := db.Search(ctx, "hello")
		others <- err
	}()
	select {
	case err := <-others:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("blocked behind the slow embedding")
	}
	close(emb.release)
	if err := <-hung; err != nil {
		t.Error(err)
	}
}
