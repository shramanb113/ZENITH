package index

import (
	"context"
	"reflect"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// identCorpus is the 4.3 probe: one long document holds the exact constant,
// and short ones repeat its words apart from each other.
var identCorpus = []struct {
	id, text string
	vec      []float32
}{
	{"scattered1", "token expired err expired token", []float32{1, 0}},
	{"scattered2", "err expired token token err", []float32{0.9, 0.1}},
	{"exact", "the middleware returns ERR_TOKEN_EXPIRED when a request arrives after the deadline " +
		"and the caller must sign in again before it can continue working with the billing service", []float32{0.5, 0.5}},
	{"other", "kubernetes cluster scheduling", []float32{0, 1}},
}

func identEngine(t *testing.T, hybrid bool, cacheSize int, semantic float64) *Engine {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WordVectors = false
	cfg.QueryCacheSize = cacheSize
	cfg.QueryCacheSemanticThreshold = semantic
	var queryVec []float32
	if hybrid {
		queryVec = []float32{1, 0}
	}
	e := NewEngine(cfg, fixedQueryEmbedder{vec: queryVec},
		ranking.NewWeightedRRFRanker(cfg.RRFConstant, cfg.MaxResults, 1.0, cfg.VectorWeight), analysis.NewStandardAnalyzer())
	e.SetAutoCompact(false)
	t.Cleanup(func() { e.Close() })
	for _, d := range identCorpus {
		var vec []float32
		if hybrid {
			vec = d.vec
		}
		if err := e.AddWithVectorAttrs(context.Background(), d.id, d.text, vec, nil); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func rankedIDs(t *testing.T, e *Engine, q string, w Weights) []string {
	t.Helper()
	res, err := e.SearchFilteredWeighted(context.Background(), q, nil, w)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range res {
		out = append(out, r.ID)
	}
	return out
}

func TestIdentBoost_ExactConstantFirst(t *testing.T) {
	for name, hybrid := range map[string]bool{"keyword": false, "hybrid": true} {
		t.Run(name, func(t *testing.T) {
			e := identEngine(t, hybrid, 0, 0)
			off := rankedIDs(t, e, "ERR_TOKEN_EXPIRED", Weights{})
			if len(off) < 3 || off[2] != "exact" {
				t.Fatalf("boost off: %v, want the exact document third (the probe)", off)
			}
			on := rankedIDs(t, e, "ERR_TOKEN_EXPIRED", Weights{Ident: 1})
			if len(on) != len(off) || on[0] != "exact" {
				t.Fatalf("boost on: %v, want the exact document first and nothing removed", on)
			}
		})
	}
}

func TestIdentBoost_NoIdentifierUnchanged(t *testing.T) {
	for _, hybrid := range []bool{false, true} {
		e := identEngine(t, hybrid, 0, 0)
		for _, q := range []string{"token expired", `"ERR_TOKEN_EXPIRED"`, "billing deadline", "no_such_name"} {
			want, err := e.SearchFiltered(context.Background(), q, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := e.SearchFilteredWeighted(context.Background(), q, nil, Weights{Ident: 5})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Errorf("hybrid=%v %q: %v, want %v", hybrid, q, got, want)
			}
		}
	}
}

func TestIdentBoost_CacheKey(t *testing.T) {
	if bucketKey("n", 1, nil, Weights{}, "e") == bucketKey("n", 1, nil, Weights{Ident: 1}, "e") {
		t.Error("Weights.Ident is not in the bucket key")
	}
	// The same embedding for every query: the near-duplicate scan must still
	// keep queries with different identifiers apart once the boost is on.
	e := identEngine(t, true, 100, 0.9)
	off := rankedIDs(t, e, "ERR_TOKEN_EXPIRED", Weights{})
	on := rankedIDs(t, e, "ERR_TOKEN_EXPIRED", Weights{Ident: 1})
	if reflect.DeepEqual(off, on) || on[0] != "exact" {
		t.Errorf("cached: off %v, on %v", off, on)
	}
	if got := rankedIDs(t, e, "token err_expired", Weights{Ident: 1}); got[0] == "exact" {
		t.Errorf("another identifier got the cached answer: %v", got)
	}
	if err := (Weights{Ident: -1}).Validate(); err == nil {
		t.Error("negative Ident accepted")
	}
}

func TestIdentCandidates_Cap(t *testing.T) {
	e := identEngine(t, false, 0, 0)
	kw := map[uint64]float64{}
	var best uint64
	for id, name := range e.idMapping {
		kw[id] = 1
		if name == "exact" {
			best = id
		}
	}
	kw[best] = 2
	if got := e.identCandidates(kw, nil, 10); len(got) != len(kw) {
		t.Errorf("under the cap: %d of %d", len(got), len(kw))
	}
	got := e.identCandidates(kw, nil, 1)
	if _, ok := got[best]; len(got) != 1 || !ok {
		t.Errorf("cap 1 = %v, want the best keyword candidate %d", got, best)
	}
}
