// Package retrieval turns ranked search hits into something an LLM prompt can
// use: near-duplicate suppression (Diversify) and a token-budgeted context
// with numbered citations (Assemble). It knows nothing about the index; callers
// hand it text and scores.
package retrieval

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Hit is one ranked retrieval result, best first in a slice.
type Hit struct {
	ID     string         // chunk or document id as stored
	Text   string         // the passage to put in the prompt
	Source string         // human-readable origin (file name, URL); optional
	Score  float64        // retrieval score; informational
	Attrs  map[string]any // metadata carried through to the citation
}

// Budget bounds a context. Count measures a string in the caller's tokens;
// nil means ApproxTokens.
type Budget struct {
	MaxTokens int
	Count     func(string) int
}

// Citation ties a number in the context text back to its hit.
type Citation struct {
	N      int
	ID     string
	Source string
	Attrs  map[string]any
}

// Context is the assembled prompt material.
type Context struct {
	Text      string     // "[1] first passage\n\n[2] second passage ..."
	Citations []Citation // N matches the bracketed numbers in Text
	Tokens    int        // size of Text under Budget.Count
	Truncated bool       // at least one hit was left out for lack of room
}

// WordCount counts whitespace-separated words. Useful as a deterministic
// stand-in for a tokenizer.
func WordCount(s string) int { return len(strings.Fields(s)) }

// ApproxTokens estimates tokens as characters/4, the usual rule of thumb for
// English text with BPE tokenizers.
func ApproxTokens(s string) int { return (utf8.RuneCountInString(s) + 3) / 4 }

// Assemble packs hits, best first, into a context that fits the budget. A hit
// that does not fit in what is left is skipped, not allowed to block smaller
// hits behind it. Each included hit is prefixed "[n] " and listed in
// Citations with the same n. The bracket prefix counts against the budget.
func Assemble(hits []Hit, b Budget) Context {
	count := b.Count
	if count == nil {
		count = ApproxTokens
	}
	var out Context
	var sb strings.Builder
	for _, h := range hits {
		if strings.TrimSpace(h.Text) == "" {
			continue
		}
		n := len(out.Citations) + 1
		piece := fmt.Sprintf("[%d] %s", n, strings.TrimSpace(h.Text))
		cost := count(piece)
		if b.MaxTokens > 0 && out.Tokens+cost > b.MaxTokens {
			out.Truncated = true
			continue
		}
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString(piece)
		out.Tokens += cost
		out.Citations = append(out.Citations, Citation{N: n, ID: h.ID, Source: h.Source, Attrs: h.Attrs})
	}
	out.Text = sb.String()
	return out
}
