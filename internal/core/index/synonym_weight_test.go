package index

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// synonymEngine is keyword-only and holds one document that says the query word
// and one that only holds three synonyms of it.
func synonymEngine(t *testing.T, weight float64) *Engine {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WordVectors = false
	cfg.SynonymWeight = weight
	e := NewEngine(cfg, embedding.NewDeterministicEmbedder(384), ranking.NewRRFRanker(0, 0), analysis.NewStandardAnalyzer())
	e.SetAutoCompact(false)
	t.Cleanup(func() { e.Close() })
	for id, text := range map[string]string{
		"exact": "the token was rejected by the gateway after the session closed",
		"syn":   "word term lexeme",
	} {
		if err := e.Add(context.Background(), id, text); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func synSearch(t *testing.T, e *Engine, query string) []string {
	t.Helper()
	rs, err := e.SearchFiltered(context.Background(), query, nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(rs))
	for i, r := range rs {
		ids[i] = r.ID
	}
	return ids
}

func TestSynonyms_OffByDefault(t *testing.T) {
	if got := synSearch(t, synonymEngine(t, config.DefaultConfig().SynonymWeight), "token"); !slices.Equal(got, []string{"exact"}) {
		t.Fatalf("token = %v, want only the document that says it", got)
	}
}

func TestSynonyms_CountForLessThanTheWord(t *testing.T) {
	if got := synSearch(t, synonymEngine(t, 0.2), "token"); !slices.Equal(got, []string{"exact", "syn"}) {
		t.Fatalf("token = %v, want the exact word first and the synonyms after", got)
	}
}

// A user who loads a synonym file means it, so it applies although the built-in
// table is off.
func TestSynonyms_UserLoadedApplyByDefault(t *testing.T) {
	if _, err := analysis.LoadSynonyms(strings.NewReader("qzvpnx -> qztunnelx"), analysis.NewStandardAnalyzer()); err != nil {
		t.Fatal(err)
	}
	e := synonymEngine(t, 0)
	if err := e.Add(context.Background(), "mine", "restart the qztunnelx daemon"); err != nil {
		t.Fatal(err)
	}
	if got := synSearch(t, e, "qzvpnx"); !slices.Contains(got, "mine") {
		t.Fatalf("qzvpnx = %v, want the user's synonym to match", got)
	}
}

// Explain reports what search used: no synonym hit for a synonym search ignored.
func TestSynonyms_ExplainAgreesWithSearch(t *testing.T) {
	ctx := context.Background()
	e := synonymEngine(t, 0)
	_, hits, err := e.ExplainIDs(ctx, "token", []string{"exact", "syn"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.ID == "syn" {
			t.Fatalf("explain reports %+v for a document search does not return", h)
		}
	}
	on := synonymEngine(t, 0.2)
	_, hits, err = on.ExplainIDs(ctx, "token", []string{"syn"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, full, err := on.ExplainFiltered(ctx, "token", nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(full, func(h ExplainHit) bool { return h.ID == "syn" })
	if len(hits) != 1 || i < 0 || hits[0].Lexical != full[i].Lexical || hits[0].Lexical <= 0 {
		t.Fatalf("ExplainIDs %+v, ExplainFiltered %+v", hits, full)
	}
}

// plainTerms is a query of words the user typed, for tests that drive the
// lexical pass directly.
func plainTerms(words []string) []ranking.WeightedTerm {
	out := make([]ranking.WeightedTerm, len(words))
	for i, w := range words {
		out[i] = ranking.WeightedTerm{Term: w, Weight: 1}
	}
	return out
}
