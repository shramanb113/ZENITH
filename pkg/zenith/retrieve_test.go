package zenith

import (
	"context"
	"strings"
	"testing"
)

func words(s string) int { return len(strings.Fields(s)) }

func openRetrieveDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// Retrieve answers "give me prompt material for this query": relevant text,
// numbered, with citations back to the stored documents, inside the budget.
func TestRetrieve_ReturnsCitedContextWithinBudget(t *testing.T) {
	ctx := context.Background()
	db := openRetrieveDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.AddWithAttrs(ctx, "go-doc", "Go channels let goroutines communicate safely without locks", Attrs{"src": "go.dev"}))
	must(db.Add(ctx, "rust-doc", "Rust ownership rules prevent data races at compile time"))
	must(db.Add(ctx, "cook-doc", "Slow roasting tomatoes concentrates their sweetness for sauces"))

	pc, err := db.Retrieve(ctx, "goroutines channels", RetrieveOptions{MaxTokens: 40, CountTokens: words})
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.Citations) == 0 {
		t.Fatal("no citations for a query that matches go-doc")
	}
	if pc.Citations[0].ID != "go-doc" {
		t.Fatalf("top citation = %q, want go-doc", pc.Citations[0].ID)
	}
	if !strings.Contains(pc.Text, "[1] Go channels") {
		t.Fatalf("context text missing numbered passage: %q", pc.Text)
	}
	if pc.Tokens > 40 {
		t.Fatalf("context is %d tokens, budget 40", pc.Tokens)
	}
	if pc.Citations[0].Attrs["src"] != "go.dev" {
		t.Fatalf("citation lost the document's attrs: %+v", pc.Citations[0].Attrs)
	}
}

// Two near-identical documents must not crowd out a different one when the
// budget only holds two passages.
func TestRetrieve_SuppressesNearDuplicates(t *testing.T) {
	ctx := context.Background()
	db := openRetrieveDB(t)
	_ = db.Add(ctx, "a", "the deployment pipeline builds the container image and pushes it to the registry")
	_ = db.Add(ctx, "a-copy", "the deployment pipeline builds the container image and pushes it to the registry daily")
	_ = db.Add(ctx, "b", "rollback of the deployment pipeline restores the previous release from the registry")

	pc, err := db.Retrieve(ctx, "deployment pipeline registry", RetrieveOptions{MaxTokens: 40, CountTokens: words})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, c := range pc.Citations {
		got[c.ID] = true
	}
	if !got["b"] {
		t.Fatalf("distinct document b was crowded out: %+v", pc.Citations)
	}
	if got["a"] && got["a-copy"] {
		t.Fatalf("both near-duplicates were kept: %+v", pc.Citations)
	}
}

func TestRetrieve_NoMatchIsAnEmptyContextNotAnError(t *testing.T) {
	db := openRetrieveDB(t)
	pc, err := db.Retrieve(context.Background(), "anything", RetrieveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if pc.Text != "" || len(pc.Citations) != 0 {
		t.Fatalf("expected empty context, got %+v", pc)
	}
}
