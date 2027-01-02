// A Go program talking to a running ZENITH server. Start one first:
//
//	zenith serve --http 127.0.0.1:7700 --key change-me
//
// then, with the same value in ZENITH_KEY:
//
//	go run ./examples/go-client
//
// The program creates the collection "example", uses it and deletes it. It uses
// the server's admin key throughout; give an application the collection's own
// key, which CreateCollection returns once.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func main() {
	url := os.Getenv("ZENITH_URL")
	if url == "" {
		url = "http://127.0.0.1:7700"
	}
	c := zenith.NewClient(url, os.Getenv("ZENITH_KEY"),
		zenith.WithHTTPClient(&http.Client{Timeout: time.Minute}))
	if err := run(context.Background(), c); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, c *zenith.Client) error {
	const col = "example"
	info, key, err := c.CreateCollection(ctx, col, zenith.CreateCollectionOptions{MaxDocs: 1000})
	var apiErr *zenith.APIError
	if errors.As(err, &apiErr) {
		return fmt.Errorf("%s: %s", apiErr.Code, apiErr.Message)
	}
	if err != nil {
		return err
	}
	defer c.DeleteCollection(ctx, col) //nolint:errcheck
	fmt.Println("created", info.ID, "with its own key of", len(key), "characters")

	up, err := c.UpsertDocuments(ctx, col, []zenith.Document{
		{ID: "refunds", Text: "Refunds are accepted within 30 days of delivery.", Attrs: zenith.Attrs{"team": "support", "year": 2026}},
		{ID: "shipping", Text: "Orders ship on weekdays.", Attrs: zenith.Attrs{"team": "logistics", "year": 2025}},
	})
	if err != nil {
		return err
	}
	fmt.Println("stored", up.Upserted, "documents")

	res, err := c.Search(ctx, col,
		[]zenith.SearchQuery{{ID: "typo", Text: "refnds"}, {ID: "ship", Text: "when do orders ship"}},
		zenith.WithSearchLimit(3), zenith.WithSearchOffset(0), zenith.WithMinSemantic(0),
		zenith.WithSearchFilter(zenith.Exists("team")), zenith.WithSearchFacets([]string{"team"}, 5),
		zenith.WithSearchWeights(2, 0, 0), zenith.WithSearchSort("year", true))
	if err != nil {
		return err
	}
	for id, r := range res {
		for _, h := range r.Hits {
			fmt.Printf("%s -> %s %.2f %s\n", id, h.ID, h.Relevance, h.Text)
		}
	}

	terms, err := c.Suggest(ctx, col, "ref", 5)
	if err != nil {
		return err
	}
	facets, err := c.Facets(ctx, col, []string{"team"}, 5)
	if err != nil {
		return err
	}
	text, err := c.GetDocument(ctx, col, "refunds")
	if err != nil {
		return err
	}
	fmt.Println("suggest:", terms, "facets:", facets["team"])
	fmt.Println("get:", text)

	// IngestFile uploads a PDF or an image; the server extracts its text:
	//	c.IngestFile(ctx, col, "manual", "manual.pdf", nil)

	stat, err := c.StatCollection(ctx, col)
	if err != nil {
		return err
	}
	all, err := c.ListCollections(ctx)
	if err != nil {
		return err
	}
	if _, err := c.RotateKey(ctx, col); err != nil {
		return err
	}
	fmt.Println("documents:", stat.DocCount, "collections:", len(all))
	return c.DeleteDocument(ctx, col, "shipping")
}
