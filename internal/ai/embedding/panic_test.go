package embedding

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

type panickingRemote struct{ Embedder }

func (panickingRemote) IsRemote() bool { return true }
func (panickingRemote) Embed(context.Context, string) ([]float32, error) {
	panic("remote model")
}

// A remote model is called through DoChan, which would panic on a goroutine.
func TestCachedRemoteModelPanicIsAnError(t *testing.T) {
	c, err := NewCachingEmbedder(panickingRemote{NewDeterministicEmbedder(4)}, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Embed(context.Background(), "x"); !errors.Is(err, ErrRemote) {
		t.Fatalf("err = %v, want ErrRemote", err)
	}
}

type panickingTransport struct{}

func (panickingTransport) RoundTrip(*http.Request) (*http.Response, error) { panic("transport") }

func TestAPanickingRequestAnswersItsCallers(t *testing.T) {
	r, err := NewOllama(RemoteConfig{Model: "m", Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	r.client = &http.Client{Transport: panickingTransport{}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for range 2 { // the slot is free for the next call
		if _, err := r.EmbedBatch(ctx, []string{"a", "b"}); !errors.Is(err, ErrRemote) || ctx.Err() != nil {
			t.Fatalf("err = %v, ctx = %v", err, ctx.Err())
		}
	}
}
