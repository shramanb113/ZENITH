// Search inside a Go program: typos, filters, and passages for a prompt.
//
//	go run ./examples/go
//
// Without a model this is keyword search. For search by meaning pass
// zenith.WithOllama("", "nomic-embed-text") to Open.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "zenith-example")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	db, err := zenith.Open(filepath.Join(dir, "tickets.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	tickets := []struct{ id, text, team string }{
		{"INC-1", "Kubernetes pods restarted because the memory limit was too low.", "platform"},
		{"INC-2", "Kubernetes ingress returned 502 during a certificate rotation.", "platform"},
		{"INC-3", "Invoices were sent twice after a retry.", "billing"},
	}
	for _, t := range tickets {
		if err := db.AddWithAttrs(ctx, t.id, t.text, map[string]any{"team": t.team}); err != nil {
			return err
		}
	}

	results, err := db.Search(ctx, "kubernetse memroy", zenith.WithFilter(zenith.Eq("team", "platform")))
	if err != nil {
		return err
	}
	fmt.Println("search despite two typos:")
	for _, r := range results {
		fmt.Println("  ", r.ID)
	}

	found, err := db.Retrieve(ctx, "why were invoices sent twice?", zenith.RetrieveOptions{})
	if err != nil {
		return err
	}
	fmt.Println("passages for a prompt:")
	fmt.Println(found.Text)
	return nil
}
