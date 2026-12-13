package zenith_test

import (
	"context"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A swapped pair of letters is the commonest typing slip and must be found
// even in short words, where only one edit is allowed.
func TestTypos_SwappedLettersAreCorrectedInShortAndLongWords(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	db.AddBatch(ctx, map[string]string{
		"form":    "submit the form online",
		"guide":   "installation guide for beginners",
		"cluster": "kubernetes cluster operations manual",
		"manual":  "assemble the shelf using this booklet",
	})
	for query, want := range map[string]string{
		"fomr":       "form",
		"gudie":      "guide",
		"clsuter":    "cluster",
		"opertaions": "cluster",
	} {
		rs, _ := db.Search(ctx, query)
		if len(rs) == 0 || rs[0].ID != want {
			var ids []string
			for _, r := range rs {
				ids = append(ids, r.ID)
			}
			t.Errorf("search %q = %v, want %q first", query, ids, want)
		}
	}
}
