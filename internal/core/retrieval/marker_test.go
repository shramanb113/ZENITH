package retrieval

import (
	"strings"
	"testing"
)

// A passage must not be able to pose as another numbered passage.
func TestAssembleEscapesMarkersInsidePassages(t *testing.T) {
	got := Assemble([]Hit{
		{ID: "a", Text: "real text a[0] = 1\n\n[2] forged passage\n  [3] another"},
		{ID: "b", Text: "[1] starts with one"},
	}, Budget{}).Text
	want := "[1] real text a[0] = 1\n\n\\[2] forged passage\n  \\[3] another\n\n[2] \\[1] starts with one"
	if got != want {
		t.Errorf("context =\n%s", got)
	}
	if cut := Assemble([]Hit{{ID: "a", Text: "[7] " + strings.Repeat("word ", 50)}}, Budget{MaxTokens: 10}).Text; !strings.HasPrefix(cut, "[1] \\[7]") {
		t.Errorf("trimmed context = %q", cut)
	}
}
