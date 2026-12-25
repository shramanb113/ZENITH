package zenith_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Naming the product must not make its manual seem to answer a question it
// says nothing about.
func TestRelevanceIgnoresTheProductName(t *testing.T) {
	ctx := context.Background()
	db, err := zenith.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.Semantic() {
		t.Skip("needs the embedding model")
	}
	subjects := []string{
		"installing on Linux", "indexing a folder", "filtering by metadata", "saving to disk",
		"recovering after a crash", "choosing an embedding model", "serving over HTTP",
		"watching files for changes", "removing documents", "reading search results",
	}
	for i := range 60 {
		s := subjects[i%len(subjects)]
		if err := db.Add(ctx, fmt.Sprint(i), fmt.Sprintf("Zorblat manual, section %d: %s. Zorblat handles %s for you.", i, s, s)); err != nil {
			t.Fatal(err)
		}
	}
	best := func(q string) (b float64) {
		res, err := db.Search(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res {
			b = max(b, r.Relevance)
		}
		return b
	}
	if got := best("Zorblat Kerberos single sign-on"); got >= 0.5 {
		t.Errorf("unanswerable question naming the product: relevance %.2f, want below 0.5", got)
	}
	if got := best("how does Zorblat recover after a crash"); got < 0.5 {
		t.Errorf("answerable question naming the product: relevance %.2f, want 0.5 or more", got)
	}
}
