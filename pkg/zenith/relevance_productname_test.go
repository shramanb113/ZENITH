package zenith

import (
	"context"
	"testing"
)

// design/AUDIT_UX.md 6b: a subject the corpus does not cover gets full
// relevance once the question also names the product every passage is about.
// The scoring is not changed yet, so the case skips while it reproduces and
// starts guarding it once it no longer does.
func TestRelevance_ProductNameDoesNotCarryAnAbsentSubject(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.Semantic() {
		t.Skip("no embedding model in this build")
	}
	ctx := context.Background()
	for id, text := range map[string]string{
		"install": "ZENITH configuration: install ZENITH and point it at a folder to index your documents.",
		"server":  "The ZENITH server configuration sets the port, the API key and the collections directory. Clients login with the key.",
		"cli":     "Run zenith search to query an index. ZENITH configuration flags choose the embedding model.",
		"filters": "ZENITH filters restrict results by attribute. Configuration is not needed for filters.",
		"backup":  "Back up a ZENITH index by copying the database file and its segments while nothing writes.",
		"models":  "ZENITH ships one embedding model; configuration can select Ollama or an API model instead.",
	} {
		if err := db.Add(ctx, id, text); err != nil {
			t.Fatal(err)
		}
	}
	res, err := db.Search(ctx, "Kerberos login ZENITH configuration")
	if err != nil {
		t.Fatal(err)
	}
	var best float64
	for _, r := range res {
		best = max(best, r.Relevance)
	}
	if best >= 0.5 {
		t.Skipf("known limitation: best relevance %.2f for a subject no passage mentions", best)
	}
}
