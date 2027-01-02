package zenith_test

import (
	"context"
	"fmt"
	"log"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Keyword search needs no model; WithBM25Only keeps this example the same on
// every machine.
func Example() {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	if err := db.Add(ctx, "refunds.md", "Refunds are paid within five days."); err != nil {
		log.Fatal(err)
	}
	if err := db.Add(ctx, "shipping.md", "Orders ship on weekdays."); err != nil {
		log.Fatal(err)
	}

	results, err := db.Search(ctx, "refnds") // a typo still matches
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(results[0].ID)
	// Output: refunds.md
}

// Retrieve returns passages ready to put in a prompt, with their sources.
func ExampleDB_Retrieve() {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	if err := db.Add(ctx, "refunds.md", "Refunds are paid within five days."); err != nil {
		log.Fatal(err)
	}
	prompt, err := db.Retrieve(ctx, "when are refunds paid", zenith.RetrieveOptions{})
	if err != nil {
		log.Fatal(err)
	}
	for _, c := range prompt.Citations {
		fmt.Println(c.N, c.Source)
	}
	// Output: 1 refunds.md
}

// AddWithAttrs and WithFilter narrow a search by metadata.
func ExampleWithFilter() {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	for tenant, id := range map[string]string{"acme": "a.md", "globex": "g.md"} {
		if err := db.AddWithAttrs(ctx, id, "quarterly invoice", zenith.Attrs{"tenant": tenant}); err != nil {
			log.Fatal(err)
		}
	}
	results, err := db.Search(ctx, "invoice", zenith.WithFilter(zenith.Eq("tenant", "acme")))
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range results {
		fmt.Println(r.ID)
	}
	// Output: a.md
}
