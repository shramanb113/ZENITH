package zenith

import (
	"context"
	"errors"
	"math"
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

func TestRetrieve_DropsPassagesThatDoNotAnswer(t *testing.T) {
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for id, text := range map[string]string{
		"refunds":    "Refund policy: customers may return items within thirty days for a full refund.",
		"postgres":   "PostgreSQL is a relational database with strong transaction guarantees.",
		"accounting": "Contact Smith in accounting about the quarterly invoice.",
	} {
		if err := db.Add(ctx, id, text); err != nil {
			t.Fatal(err)
		}
	}

	pc, err := db.Retrieve(ctx, "what is the refund window", RetrieveOptions{MaxTokens: 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.Citations) != 1 || pc.Citations[0].Source != "refunds" {
		t.Fatalf("only the refund policy answers the question; got citations %+v", pc.Citations)
	}

	// An unanswerable question yields an empty context, not the least-bad guesses.
	pc, err = db.Retrieve(ctx, "best pizza recipe", RetrieveOptions{MaxTokens: 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.Citations) != 0 || pc.Text != "" {
		t.Fatalf("nothing answers this; got %q", pc.Text)
	}

	// The threshold is the caller's to move: "refund window" only half-matches
	// the policy (relevance about 0.4), so a strict bar drops it and -1 keeps it.
	strict, err := db.Retrieve(ctx, "refund window", RetrieveOptions{MaxTokens: 500, MinRelevance: 0.9})
	if err != nil {
		t.Fatal(err)
	}
	if len(strict.Citations) != 0 {
		t.Fatalf("a half-matched passage must not pass a 0.9 bar, got %+v", strict.Citations)
	}
	all, err := db.Retrieve(ctx, "refund window", RetrieveOptions{MaxTokens: 500, MinRelevance: -1})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Citations) != 1 {
		t.Fatalf("MinRelevance -1 keeps every candidate, got %+v", all.Citations)
	}
}

func TestRetrieve_RejectsOutOfRangeDiversity(t *testing.T) {
	db := openRetrieveDB(t)
	for _, d := range []float64{-0.5, 1.5, math.NaN()} {
		_, err := db.Retrieve(context.Background(), "x", RetrieveOptions{Diversity: d})
		if !errors.Is(err, ErrInvalidOption) {
			t.Errorf("Diversity %v: err = %v, want ErrInvalidOption", d, err)
		}
	}
	if _, err := db.Retrieve(context.Background(), "x", RetrieveOptions{Diversity: 1}); err != nil {
		t.Errorf("Diversity 1 is valid: %v", err)
	}
}
