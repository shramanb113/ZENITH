package retrieval

import (
	"slices"
	"testing"
)

func TestCapPerSource(t *testing.T) {
	hits := []Hit{
		{ID: "a0", Source: "a"}, {ID: "a1", Source: "a"}, {ID: "b0", Source: "b"},
		{ID: "a2", Source: "a"}, {ID: "b1", Source: "b"}, {ID: "c0", Source: "c"},
	}
	all := []string{"a0", "a1", "b0", "a2", "b1", "c0"}
	for _, tc := range []struct {
		n    int
		want []string
	}{
		{1, []string{"a0", "b0", "c0"}},
		{2, []string{"a0", "a1", "b0", "b1", "c0"}},
		{0, all},
		{-1, all},
	} {
		in := slices.Clone(hits)
		var got []string
		for _, h := range CapPerSource(in, tc.n) {
			got = append(got, h.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("n=%d: %v, want %v", tc.n, got, tc.want)
		}
		for i, h := range in {
			if h.ID != hits[i].ID {
				t.Fatalf("n=%d modified its input", tc.n)
			}
		}
	}
	if got := CapPerSource(nil, 1); len(got) != 0 {
		t.Errorf("empty input: %v", got)
	}
}
