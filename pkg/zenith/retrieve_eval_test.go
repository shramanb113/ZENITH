package zenith_test

import (
	"context"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A small labelled set measuring what Retrieve is for: the passage that
// answers the question must land in the packed context, and near-duplicates
// must not crowd out other relevant passages. The numbers are logged so a
// regression shows as a change, and floors fail the build.
func TestRetrieveQuality_AnswerIsInContextAndDuplicatesDoNotCrowdItOut(t *testing.T) {
	ctx := context.Background()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	corpus := map[string]string{
		"refund-a":   "Refund policy: customers may return items within 30 days for a full refund to the original payment method.",
		"refund-b":   "Refund policy: customers may return items within 30 days for a full refund to the original payment method today.",
		"refund-c":   "Refund policy: customers may return items within 30 days for a full refund to the original payment method online.",
		"shipping":   "Shipping takes five business days and orders above fifty dollars ship free within the country.",
		"warranty":   "The warranty covers manufacturing defects for two years from the date of purchase.",
		"password":   "To reset a forgotten password open settings, choose security, and request a reset link by email.",
		"privacy":    "We never sell personal data and you may request deletion of your account data at any time.",
		"encryption": "All stored files are encrypted at rest with AES-256 and in transit with TLS.",
	}
	if err := db.AddBatch(ctx, corpus); err != nil {
		t.Fatal(err)
	}

	type q struct {
		query string
		want  string // a document id (or prefix of a family) that must be cited
	}
	queries := []q{
		{"how long do I have to return an item for a refund", "refund-"},
		{"how many days does shipping take", "shipping"},
		{"how do I reset my password", "password"},
		{"how long is the warranty", "warranty"},
		{"is my data encrypted", "encryption"},
	}
	found := 0
	for _, c := range queries {
		pc, err := db.Retrieve(ctx, c.query, zenith.RetrieveOptions{MaxTokens: 400})
		if err != nil {
			t.Fatal(err)
		}
		for _, cite := range pc.Citations {
			if len(cite.ID) >= len(c.want) && cite.ID[:len(c.want)] == c.want {
				found++
				break
			}
		}
	}
	t.Logf("answer-in-context: %d/%d", found, len(queries))
	if found < len(queries) {
		t.Errorf("answer present for %d of %d questions", found, len(queries))
	}

	// With three near-identical refund passages, a diversified context must
	// not spend its budget on all three.
	pc, err := db.Retrieve(ctx, "refund policy return items", zenith.RetrieveOptions{MaxTokens: 400, Diversity: 0.3})
	if err != nil {
		t.Fatal(err)
	}
	refunds := 0
	for _, cite := range pc.Citations {
		if len(cite.ID) > 7 && cite.ID[:7] == "refund-" {
			refunds++
		}
	}
	t.Logf("near-duplicate refund passages kept: %d of 3", refunds)
	if refunds > 1 {
		t.Errorf("kept %d near-duplicate refund passages, want 1", refunds)
	}
}
