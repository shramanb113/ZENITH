package index

import (
	"context"
	"fmt"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

func TestWithoutCommonWords(t *testing.T) {
	cfg := config.DefaultConfig()
	e := NewEngine(cfg, embedding.NewDeterministicEmbedder(384), ranking.NewRRFRanker(cfg.RRFConstant, 0), analysis.NewStandardAnalyzer())
	ctx := context.Background()
	for i := range 10 {
		text := fmt.Sprintf("Acme manual page %d", i)
		if i < 5 {
			text += " about login"
		}
		if err := e.Add(ctx, fmt.Sprint(i), text); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]string{
		"Kerberos login Acme": "Kerberos login", // the name is everywhere
		"does Acme's login":   "does login",
		"login page":          "login",       // "page" is on every page, "login" on half
		"Acme manual":         "Acme manual", // nothing else would be left
		"Kerberos login":      "Kerberos login",
	} {
		if got := e.WithoutCommonWords(query, 0.7); got != want {
			t.Errorf("WithoutCommonWords(%q) = %q, want %q", query, got, want)
		}
	}
}
