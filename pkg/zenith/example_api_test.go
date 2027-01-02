package zenith_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// open returns a keyword-only index in memory, so that the examples need no
// model and no files.
func open() *zenith.DB {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		log.Fatal(err)
	}
	return db
}

// folder writes a small folder of documents and returns it.
func folder() string {
	dir, err := os.MkdirTemp("", "zenith-example")
	if err != nil {
		log.Fatal(err)
	}
	text := "# Refunds\n\nRefunds are accepted within 30 days of delivery.\n"
	if err := os.WriteFile(filepath.Join(dir, "refunds.md"), []byte(text), 0o600); err != nil {
		log.Fatal(err)
	}
	return dir
}

// AddBatch stores many documents at once, faster than Add in a loop.
func ExampleDB_AddBatch() {
	db := open()
	defer db.Close()
	ctx := context.Background()

	err := db.AddBatch(ctx, map[string]string{"a": "Helm charts", "b": "Kubernetes operators"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(db.Count(), db.IDs(""))
	// Output: 2 [a b]
}

// AddTransaction stores all of its documents or none of them, and RemoveBatch
// and RemoveByPrefix take many out in one step.
func ExampleDB_AddTransaction() {
	db := open()
	defer db.Close()
	ctx := context.Background()

	docs := map[string]string{"inc/1": "pods restarted", "inc/2": "ingress failed", "note": "a note"}
	if err := db.AddTransaction(ctx, docs); err != nil {
		log.Fatal(err)
	}
	n, err := db.RemoveByPrefix(ctx, "inc/")
	if err != nil {
		log.Fatal(err)
	}
	if err := db.RemoveBatch(ctx, []string{"note"}); err != nil {
		log.Fatal(err)
	}
	fmt.Println(n, db.Count())
	// Output: 2 0
}

// AddDir indexes every text file and PDF of a folder. Running it again adds
// what is new, replaces what changed and removes what is gone.
func ExampleDB_AddDir() {
	dir := folder()
	defer os.RemoveAll(dir)
	db := open()
	defer db.Close()
	ctx := context.Background()

	first, err := db.AddDir(ctx, dir)
	if err != nil {
		log.Fatal(err)
	}
	again, err := db.AddDir(ctx, dir)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(first.Added, again.Unchanged)
	// Output: 1 1
}

// AddFile cuts one file into passages; ReadRange reads lines of what was
// stored, without going back to the disk; RemoveFile takes the file out.
func ExampleDB_AddFile() {
	dir := folder()
	defer os.RemoveAll(dir)
	db := open()
	defer db.Close()
	ctx := context.Background()

	n, err := db.AddFile(ctx, filepath.Join(dir, "refunds.md"), zenith.FileID("refunds.md"))
	if err != nil {
		log.Fatal(err)
	}
	span, found, err := db.ReadRange("refunds.md", zenith.ReadOptions{StartLine: 3, EndLine: 3})
	if err != nil {
		log.Fatal(err)
	}
	removed, err := db.RemoveFile(ctx, "refunds.md")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(n, found, removed)
	fmt.Println(span.Text)
	// Output:
	// 1 true 1
	// Refunds are accepted within 30 days of delivery.
}

// AddURL indexes a git repository or a bucket. Your own git, aws, gsutil or
// azcopy copies it with your own login.
func ExampleDB_AddURL() {
	db := open()
	defer db.Close()

	report, err := db.AddURL(context.Background(), "https://github.com/owner/repo", zenith.FileRef("main"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(report.Added, "files from", report.Dir)
}

// SearchWithFacets counts the values of attributes among the matches.
func ExampleDB_SearchWithFacets() {
	db := open()
	defer db.Close()
	ctx := context.Background()

	for id, team := range map[string]string{"1": "platform", "2": "platform", "3": "billing"} {
		if err := db.AddWithAttrs(ctx, id, "deploy failed", zenith.Attrs{"team": team}); err != nil {
			log.Fatal(err)
		}
	}
	_, facets, err := db.SearchWithFacets(ctx, "deploy", []string{"team"}, 10)
	if err != nil {
		log.Fatal(err)
	}
	for _, f := range facets["team"] {
		fmt.Println(f.Value, f.Count)
	}
	// Output:
	// platform 2
	// billing 1
}

// Suggest completes a word from the index's vocabulary.
func ExampleDB_Suggest() {
	db := open()
	defer db.Close()
	if err := db.Add(context.Background(), "a", "Kubernetes operators"); err != nil {
		log.Fatal(err)
	}
	terms, err := db.Suggest("kube", 5)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(terms)
	// Output: [kubernet]
}

// SortBy orders the matches by an attribute instead of by score.
func ExampleSortBy() {
	db := open()
	defer db.Close()
	ctx := context.Background()

	for id, year := range map[string]int{"old": 2024, "new": 2026} {
		if err := db.AddWithAttrs(ctx, id, "incident report", zenith.Attrs{"year": year}); err != nil {
			log.Fatal(err)
		}
	}
	results, err := db.Search(ctx, "incident", zenith.SortBy("year", true), zenith.Limit(5))
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range results {
		fmt.Println(r.ID)
	}
	// Output:
	// new
	// old
}

// Explain returns the raw evidence behind each result.
func ExampleExplain() {
	db := open()
	defer db.Close()
	ctx := context.Background()

	if err := db.Add(ctx, "a", "Kubernetes operators"); err != nil {
		log.Fatal(err)
	}
	results, err := db.Search(ctx, "kubernetes", zenith.Explain())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(results[0].Signals.QueryTerms, results[0].Signals.Lexical > 0)
	// Output: [kubernet] true
}

// A filter is also data, so it can come from a request or a file.
func ExampleFilterFromJSON() {
	f, err := zenith.FilterFromJSON([]byte(`{"op":"eq","field":"team","value":"platform"}`))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(f.Matches(zenith.Attrs{"team": "platform"}), f.Matches(zenith.Attrs{"team": "billing"}))
	// Output: true false
}

// WithOllama embeds with a model served by Ollama on this machine.
func ExampleWithOllama() {
	db, err := zenith.Open("search.db", zenith.WithOllama("", "nomic-embed-text"), zenith.WithRequireSemantic())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
}

// WithAPIEmbedder embeds with an OpenAI-compatible API. The text of every
// document and query is sent to it.
func ExampleWithAPIEmbedder() {
	db, err := zenith.Open("search.db",
		zenith.WithAPIEmbedder("", "text-embedding-3-small", os.Getenv("ZENITH_EMBED_API_KEY")))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
}

// NewClient talks to the collections of a running "zenith serve --http".
func ExampleNewClient() {
	ctx := context.Background()
	c := zenith.NewClient("http://127.0.0.1:7700", os.Getenv("ZENITH_KEY"))

	if _, _, err := c.CreateCollection(ctx, "handbook", zenith.CreateCollectionOptions{}); err != nil {
		log.Fatal(err)
	}
	_, err := c.UpsertDocuments(ctx, "handbook", []zenith.Document{{ID: "refunds", Text: "Refunds are paid within five days."}})
	if err != nil {
		log.Fatal(err)
	}
	res, err := c.Search(ctx, "handbook", []zenith.SearchQuery{{ID: "q", Text: "refund"}}, zenith.WithSearchLimit(3))
	if err != nil {
		log.Fatal(err)
	}
	for _, h := range res["q"].Hits {
		fmt.Println(h.ID, h.Score)
	}
}
