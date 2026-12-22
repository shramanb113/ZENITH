package chunkid

import "testing"

func TestPart_RoundTrip(t *testing.T) {
	for _, doc := range []string{"doc", "a#b", "path/to/x.md", "n#c1", "a|b", "a|"} {
		for _, i := range []int{0, 7, 12} {
			id := Part(doc, i)
			ref, ok := Parse(id)
			if !ok || ref != (Ref{Doc: doc, Index: i, Kind: "part"}) {
				t.Fatalf("Parse(%q) = %+v, %v", id, ref, ok)
			}
			if ref.String() != id {
				t.Fatalf("String() = %q, want %q", ref.String(), id)
			}
		}
	}
	if got := Part("a#b", 12); got != "a#b||c12" {
		t.Fatalf("Part = %q", got)
	}
	// The older forms still parse as before.
	for id, want := range map[string]Ref{
		"r.pdf||p3||c1||text||1.00,2.00,3.00,4.00": {Doc: "r.pdf", Page: 3, Index: 1},
		"r.pdf||p2||c0": {Doc: "r.pdf", Page: 2},
	} {
		if ref, ok := Parse(id); !ok || ref != want {
			t.Fatalf("Parse(%q) = %+v, %v; want %+v", id, ref, ok, want)
		}
	}
	for _, id := range []string{"a||", "a||x1", "a||c", "||c1"} {
		if _, ok := Parse(id); ok {
			t.Errorf("Parse(%q) accepted", id)
		}
	}
}
