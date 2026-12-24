package capi

import (
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A PDF passage records the lines of its page's extracted text. A reader of the
// PDF cannot use those, so a source that has a page gives no lines.
func TestSourceOf_PageHasNoLines(t *testing.T) {
	s := sourceOf(zenith.Citation{N: 1, ID: "m.pdf#p3#c1", Source: "m.pdf", Attrs: map[string]any{
		"source": "m.pdf", "_chunk": 1.0, "_page": 3.0, "page": 3.0, "_line": 3.0, "_line_end": 6.0,
	}})
	if s["page"] != 3.0 || s["start_line"] != nil || s["end_line"] != nil {
		t.Errorf("page %v lines %v-%v, want page 3 and no lines", s["page"], s["start_line"], s["end_line"])
	}
}

func TestSourceOf_TextFileKeepsLinesAndRelevance(t *testing.T) {
	s := sourceOf(zenith.Citation{N: 1, ID: "a.go#c0", Source: "a.go", Relevance: 0.75, Attrs: map[string]any{
		"source": "a.go", "_chunk": 0.0, "_line": 3.0, "_line_end": 6.0,
	}})
	if s["start_line"] != 3.0 || s["end_line"] != 6.0 || s["relevance"] != 0.75 {
		t.Errorf("got lines %v-%v relevance %v", s["start_line"], s["end_line"], s["relevance"])
	}
}
