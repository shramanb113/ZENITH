package zenith

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// One long file must not use up Retrieve's candidates: with one passage per
// source wanted, a file is ranked once and the other sources are still reached.
func TestRetrieve_LongFileDoesNotCrowdOutSources(t *testing.T) {
	ctx := context.Background()
	db := longDoc(t)
	path := writeFile(t, filepath.Join(t.TempDir(), "a.md"), "# Title\n\n"+longText("needle", 3000))
	if n, err := db.AddFile(ctx, path, FileID("a.md")); err != nil || n <= 30 {
		t.Fatalf("passages = %d, %v (more than the candidates are needed)", n, err)
	}
	if err := db.Add(ctx, "small", "A needle. "+strings.Repeat("Rain fell over the quiet harbour while boats waited for the tide. ", 20)); err != nil {
		t.Fatal(err)
	}
	sources := func(max int) []string {
		pc, err := db.Retrieve(ctx, "needle", RetrieveOptions{MaxTokens: 100000,
			DuplicateThreshold: -1, MinRelevance: -1, Diversity: 1, MaxPerSource: max})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range pc.Citations {
			out = append(out, c.Source)
		}
		return out
	}
	if got := sources(0); !slices.Contains(got, "small") {
		t.Errorf("default Retrieve reached only %v", got)
	}
	// A caller who wants several passages of one source still gets them.
	got := sources(-1)
	if n := len(got); n < 10 {
		t.Errorf("unlimited per source: %d passages (%v)", n, got)
	}
}
