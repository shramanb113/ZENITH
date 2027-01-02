package index

import (
	"context"
	"errors"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// scripted returns the same reply to every call: n vectors short, or empty ones.
type scripted struct {
	short, empty bool
	err          error
}

func (s scripted) Embed(context.Context, string) ([]float32, error) {
	if s.empty {
		return nil, s.err
	}
	return []float32{1, 0}, s.err
}

func (s scripted) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i], _ = s.Embed(ctx, texts[i])
	}
	if s.short {
		out = out[1:]
	}
	return out, s.err
}

func (scripted) Dimensions() int { return 2 }

func TestStrictEmbeddingReportsEveryFailure(t *testing.T) {
	ctx := context.Background()
	down := errors.New("model down")
	engine := func(m scripted) *Engine {
		return NewEngine(config.DefaultConfig(), m, ranking.NewRRFRanker(0, 0), analysis.NewStandardAnalyzer())
	}
	texts := []string{"a", "b"}
	calls := map[string]func(*Engine) error{
		"texts":   func(e *Engine) error { _, err := e.EmbedTextsStrict(ctx, texts); return err },
		"queries": func(e *Engine) error { _, err := e.EmbedQueriesStrict(ctx, texts); return err },
		"scratch": func(e *Engine) error { _, err := e.EmbedScratch(ctx, texts); return err },
		"query":   func(e *Engine) error { _, err := e.EmbedQueryStrict(ctx, "a"); return err },
	}
	for name, call := range calls {
		if err := call(engine(scripted{})); err != nil {
			t.Errorf("%s with a working model: %v", name, err)
		}
		if err := call(engine(scripted{err: down})); !errors.Is(err, down) {
			t.Errorf("%s: the model's error is lost: %v", name, err)
		}
		if call(engine(scripted{empty: true})) == nil {
			t.Errorf("%s: an empty vector was accepted", name)
		}
		if (name == "texts" || name == "scratch") && call(engine(scripted{short: true})) == nil {
			t.Errorf("%s: a missing vector was accepted", name)
		}
	}
	if _, err := engine(scripted{short: true}).EmbedTextsStrict(ctx, texts); !errors.Is(err, embedding.ErrRemote) {
		t.Errorf("a short reply is a remote failure: %v", err)
	}
	// The lenient forms give nil instead, so that text is still indexed.
	e := engine(scripted{err: down})
	if e.EmbedText(ctx, "a") != nil || e.EmbedQueryText(ctx, "a") != nil {
		t.Error("a vector from a failed model")
	}
	if v := engine(scripted{}).EmbedQueryText(ctx, "a"); len(v) != 2 {
		t.Error("query vector", v)
	}
	if v := engine(scripted{}).EmbedTexts(ctx, texts); len(v) != 2 || len(v[1]) != 2 {
		t.Error("document vectors", v)
	}
}

func TestRebuiltFSTHoldsTheVocabulary(t *testing.T) {
	e := newTestEngine()
	if err := e.Add(context.Background(), "d", "zebra crossing"); err != nil {
		t.Fatal(err)
	}
	if err := e.RebuildFST(); err != nil {
		t.Fatal(err)
	}
	if !e.FSTContains("zebra") || e.FSTContains("giraffe") {
		t.Error("FST does not match the vocabulary")
	}
}
