package zenith_test

import (
	"context"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Real knowledge bases hold long documents. The context must contain the part
// that answers the question, not nothing (because the whole document would
// not fit) and not the document's opening lines.
func TestRetrieve_LongDocumentYieldsTheAnsweringPassage(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	filler := strings.Repeat("general background material about office logistics and parking. ", 60)
	answer := "The refund window for annual subscriptions is exactly fourteen days after purchase. "
	long := filler + answer + filler
	if err := db.Add(ctx, "handbook", long); err != nil {
		t.Fatal(err)
	}

	pc, err := db.Retrieve(ctx, "refund window annual subscriptions", zenith.RetrieveOptions{MaxTokens: 150})
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.Citations) != 1 || pc.Citations[0].ID != "handbook" {
		t.Fatalf("citations = %+v, want the handbook", pc.Citations)
	}
	if !strings.Contains(pc.Text, "fourteen days") {
		t.Fatalf("context lacks the answering sentence:\n%s", pc.Text)
	}
	if pc.Tokens > 150 {
		t.Fatalf("context is %d tokens, over the 150 budget", pc.Tokens)
	}
}
