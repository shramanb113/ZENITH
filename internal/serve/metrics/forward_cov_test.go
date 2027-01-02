package metrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fake struct{ adopted *int }

func (fake) Embed(context.Context, string) ([]float32, error) { return []float32{1}, nil }
func (fake) EmbedQuery(context.Context, string) ([]float32, error) {
	return []float32{2}, nil
}
func (fake) EmbedBatch(_ context.Context, t []string) ([][]float32, error) {
	return make([][]float32, len(t)), nil
}
func (fake) Dimensions() int         { return 1 }
func (fake) IsRemote() bool          { return true }
func (f fake) AdoptDimensions(n int) { *f.adopted = n }
func (fake) CountTokens(s string) int {
	return len(s)
}
func (fake) TokenBudget() int { return 99 }

func counter(t *testing.T, name, label, value string) float64 {
	t.Helper()
	fams, err := Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, f := range fams {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			match := label == ""
			for _, l := range m.GetLabel() {
				match = match || (l.GetName() == label && l.GetValue() == value)
			}
			if match {
				sum += m.GetCounter().GetValue()
			}
		}
	}
	return sum
}

func TestInstrumentedEmbedderForwardsAndCounts(t *testing.T) {
	var adopted int
	e := InstrumentEmbedder(fake{&adopted}).(*instrumentedEmbedder)
	ctx := context.Background()
	const texts = "zenith_embedding_texts_total"
	doc, batch, query := counter(t, texts, "op", "document"), counter(t, texts, "op", "batch"), counter(t, texts, "op", "query")

	if v, err := e.Embed(ctx, "a"); err != nil || v[0] != 1 {
		t.Fatal(v, err)
	}
	if v, err := e.EmbedBatch(ctx, []string{"a", "b"}); err != nil || len(v) != 2 {
		t.Fatal(v, err)
	}
	if v, err := e.EmbedQuery(ctx, "a"); err != nil || v[0] != 2 {
		t.Fatal(v, err)
	}
	e.AdoptDimensions(7)
	if e.Dimensions() != 1 || !e.IsRemote() || adopted != 7 || e.CountTokens("abc") != 3 || e.TokenBudget() != 99 {
		t.Error("a remote model's methods are not forwarded")
	}
	if e.Name() != "unknown" || e.CacheIdentity() != "unknown" {
		t.Error("identity of an unnamed embedder")
	}
	got := [3]float64{counter(t, texts, "op", "document") - doc, counter(t, texts, "op", "batch") - batch, counter(t, texts, "op", "query") - query}
	if got != [3]float64{1, 2, 1} {
		t.Errorf("counted document, batch, query = %v", got)
	}
}

func TestQueryCacheObserver(t *testing.T) {
	o := NewQueryCacheObserver()
	hits := counter(t, "zenith_query_cache_hits_total", "tier", "exact")
	misses := counter(t, "zenith_query_cache_misses_total", "", "")
	o.ObserveQueryCacheHit("exact")
	o.ObserveQueryCacheMiss()
	if counter(t, "zenith_query_cache_hits_total", "tier", "exact") != hits+1 || counter(t, "zenith_query_cache_misses_total", "", "") != misses+1 {
		t.Error("cache counters did not move")
	}
}

func TestStreamInterceptorCountsFailures(t *testing.T) {
	const name = "zenith_errors_total"
	before := counter(t, name, "code", codes.DataLoss.String())
	info := &grpc.StreamServerInfo{FullMethod: "/t/S"}
	want := status.Error(codes.DataLoss, "no")
	in := StreamServerInterceptor()
	if err := in(nil, nil, info, func(any, grpc.ServerStream) error { return want }); !errors.Is(err, want) {
		t.Fatal(err)
	}
	if err := in(nil, nil, info, func(any, grpc.ServerStream) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := counter(t, name, "code", codes.DataLoss.String()); got != before+1 {
		t.Errorf("errors = %v, was %v", got, before)
	}
}

func TestStatusWriterUnwraps(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	if w.Unwrap() != http.ResponseWriter(rec) {
		t.Error("Unwrap")
	}
	if err := http.NewResponseController(w).Flush(); err != nil || !rec.Flushed {
		t.Error("flush did not reach the connection", err)
	}
}
