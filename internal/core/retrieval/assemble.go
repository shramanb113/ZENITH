// Package retrieval turns ranked search hits into something an LLM prompt can
// use: near-duplicate suppression (Diversify) and a token-budgeted context
// with numbered citations (Assemble). It knows nothing about the index; callers
// hand it text and scores.
package retrieval

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Hit is one ranked retrieval result, best first in a slice.
type Hit struct {
	ID     string         // chunk or document id as stored
	Text   string         // the passage to put in the prompt
	Source string         // human-readable origin (file name, URL); optional
	Score  float64        // retrieval score; informational
	// Relevance is how likely the passage answers the query, 0 to 1.
	Relevance float64
	Attrs  map[string]any // metadata carried through to the citation
}

// Budget bounds a context. Count measures a string in the caller's tokens;
// nil means ApproxTokens.
type Budget struct {
	MaxTokens int
	Count     func(string) int
	// MaxPassages caps how many hits are included; 0 is no limit.
	MaxPassages int
}

// Citation ties a number in the context text back to its hit.
type Citation struct {
	N  int
	ID string
	// Text is the passage as it was indexed, or the opening of it when it was
	// cut to fit. In Context.Text a "[n]" of its own at the start of a line is
	// escaped; here it is not.
	Text   string
	Source string
	Attrs  map[string]any
	// Relevance is how likely the passage answers the query, 0 to 1. It is
	// comparable across queries, unlike the rank order. 0 when the caller
	// turned both relevance bars off.
	Relevance float64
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
	sepCost := count("\n\n")
	for _, h := range hits {
		if b.MaxPassages > 0 && len(out.Citations) == b.MaxPassages {
			break
		}
		body := strings.TrimSpace(h.Text)
		if body == "" {
			continue
		}
		raw := body
		body = lineMarker.ReplaceAllString(body, `${1}\[${2}]`)
		n := len(out.Citations) + 1
		piece := fmt.Sprintf("[%d] %s", n, body)
		cost := count(piece)
		if sb.Len() > 0 {
			cost += sepCost
		}
		if b.MaxTokens > 0 && out.Tokens+cost > b.MaxTokens {
			out.Truncated = true
			if len(out.Citations) > 0 {
				continue
			}
			// Nothing is in yet, so dropping the best hit would return an
			// empty context. Keep as much of its opening as fits instead.
			piece = fitPrefix(n, body, b.MaxTokens, count)
			if piece == "" {
				continue
			}
			cost = count(piece)
			words := len(strings.Fields(piece)) - 1 // less the "[n]"
			raw = strings.Join(strings.Fields(raw)[:words], " ")
		}
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		sb.WriteString(piece)
		out.Tokens += cost
		out.Citations = append(out.Citations, Citation{N: n, ID: h.ID, Text: raw, Source: h.Source, Attrs: h.Attrs, Relevance: h.Relevance})
	}
	out.Text = sb.String()
	return out
}

// lineMarker is what a passage number looks like at the start of a line. In a
// passage's own text it is escaped, so that indexed text cannot pose as another
// source.
var lineMarker = regexp.MustCompile(`(?m)^([ \t]*)\[(\d+)\]`)

// fitPrefix returns "[n] " plus the longest word-prefix of body whose total
// size is within max tokens, or "" when not even one word fits.
func fitPrefix(n int, body string, max int, count func(string) int) string {
	words := strings.Fields(body)
	lo, hi, best := 1, len(words), 0
	for lo <= hi {
		mid := (lo + hi) / 2
		if count(fmt.Sprintf("[%d] %s", n, strings.Join(words[:mid], " "))) <= max {
			best, lo = mid, mid+1
		} else {
			hi = mid - 1
		}
	}
	if best == 0 {
		return ""
	}
	return fmt.Sprintf("[%d] %s", n, strings.Join(words[:best], " "))
}
