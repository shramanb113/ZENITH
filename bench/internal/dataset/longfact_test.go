package dataset

import (
	"slices"
	"strings"
	"testing"
)

func TestLongFact_Fixtures(t *testing.T) {
	set, err := LoadLongFact("../../testdata/longfact")
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Docs) != 3 || len(set.Cases) != 9 {
		t.Fatalf("%d documents, %d cases, want 3 and 9", len(set.Docs), len(set.Cases))
	}
	// Enough entries that the library measures noise against the index itself.
	if len(set.Notes) < 50 {
		t.Errorf("%d background notes, want at least 50", len(set.Notes))
	}
	// Passage length: one-line notes set the noise floor far above what prose does.
	for i, n := range set.Notes {
		if w := len(strings.Fields(n)); w < 120 || w > 260 {
			t.Errorf("note %d: %d words, want a passage of 120 to 260", i, w)
		}
	}
	for name, text := range set.Docs {
		if n := len(strings.Fields(text)); n < 1000 {
			t.Errorf("%s: %d words, not a long document", name, n)
		}
	}
	seen := map[string][]string{}
	for _, c := range set.Cases {
		seen[c.Doc] = append(seen[c.Doc], c.Position)
		planted := set.Planted(c)
		at := float64(strings.Index(planted, c.Fact)) / float64(len(planted))
		lo, hi := map[string]float64{"start": 0, "middle": 0.33, "end": 0.8}[c.Position], map[string]float64{"start": 0.25, "middle": 0.67, "end": 1}[c.Position]
		if strings.Count(planted, c.Fact) != 1 || at < lo || at > hi {
			t.Errorf("%s: fact at %.2f, want once in [%.2f, %.2f]", c.ID, at, lo, hi)
		}
		for name, text := range set.Docs {
			if strings.Contains(text, c.Fact) {
				t.Errorf("%s: %s already states the fact", c.ID, name)
			}
		}
		for i, n := range set.Notes {
			if strings.Contains(n, c.Fact) {
				t.Errorf("%s: note %d states the fact", c.ID, i)
			}
		}
	}
	for doc, positions := range seen {
		slices.Sort(positions)
		if !slices.Equal(positions, []string{"end", "middle", "start"}) {
			t.Errorf("%s: positions %v", doc, positions)
		}
	}
}
