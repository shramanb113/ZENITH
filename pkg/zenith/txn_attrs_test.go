package zenith_test

import (
	"context"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A transaction keeps each document's attributes, so a filtered search finds
// exactly the documents that were written with them.
func TestAddTransactionWithAttrs_KeepsAttributes(t *testing.T) {
	ctx := context.Background()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	err = db.AddTransactionWithAttrs(ctx,
		map[string]string{"a": "kubernetes networking guide", "b": "kubernetes storage guide"},
		map[string]zenith.Attrs{"a": {"lang": "en"}, "b": {"lang": "fr"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := db.Search(ctx, "kubernetes", zenith.WithFilter(zenith.Eq("lang", "fr")))
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].ID != "b" {
		t.Fatalf("filtered search = %+v, want only b", res)
	}
}

func TestAddTransactionWithAttrs_RejectsBadAttrsWithoutWritingAnything(t *testing.T) {
	ctx := context.Background()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	err = db.AddTransactionWithAttrs(ctx,
		map[string]string{"a": "alpha text", "b": "beta text"},
		map[string]zenith.Attrs{"b": {"": "empty key is invalid"}})
	if err == nil {
		t.Fatal("want an error for invalid attrs")
	}
	if _, found, _ := db.Get("a"); found {
		t.Fatal("document a was written although the transaction failed")
	}
}
