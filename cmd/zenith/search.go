package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/ingest/reconcile"
	"github.com/shramanb113/ZENITH/pkg/zenith"
	"github.com/spf13/cobra"
)

var searchFlags struct {
	maxResults  int
	offset      int
	where       []string
	filter      string
	rerank      bool
	rerankModel string

	sortField string
	sortDesc  bool
	explain   bool

	vectorWeight   float64
	phoneticWeight float64
	rrfK           float64

	facets    []string
	facetTopK int

	minRelevance float64 // hide results less relevant than this
	showAll      bool    // show every candidate, however weak
	json         bool    // print machine-readable JSON output
}

type searchJSONResult struct {
	ID        string  `json:"id"`
	Relevance float64 `json:"relevance"`
	Text      string  `json:"text"`
}

type searchJSONOutput struct {
	Results []searchJSONResult `json:"results"`
	Total   int                `json:"total"`
}

// indexExists reports whether anything was ever written at path: the index, or
// the log of one not yet saved, or an old journal still to be imported.
// requireIndex refuses to report on, or create, an index that is not there.
func requireIndex() error {
	if indexExists(cliFlags.dbPath) {
		return nil
	}
	return fmt.Errorf("no index at %s: run \"zenith index <folder>\" first, or point --db at your index", cliFlags.dbPath)
}

func indexExists(path string) bool {
	for _, p := range []string{path, path + ".wal", effectiveStorageDir()} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

var searchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Query the local index",
	Long: `Loads the local index from zenith.db and runs a hybrid search query.
No server needed — the engine runs in-process.

The query goes through the full pipeline:
  1. Lexical scoring  (BM25 + edge n-grams + phonetic)
  2. Fuzzy matching   (BK-tree Levenshtein)
  3. Semantic scoring (vector cosine via embedder)
  4. RRF fusion

In a one-line search with at most eight words outside the quotes, a
double-quoted part is a phrase every result must contain, words
adjacent and in order (after the same stemming and stop-word removal as the
documents). Keep the quotes away from your shell:

  zenith search '"machine learning" python'

--facets counts attribute values over every match (not just the page shown).
With --facets and no query, it counts over every document in the index.`,

	Args: func(cmd *cobra.Command, args []string) error {
		if strings.TrimSpace(strings.Join(args, " ")) == "" && len(searchFlags.facets) == 0 {
			return errors.New("requires a query (or --facets with no query, for corpus-wide counts)")
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()
		query := strings.Join(args, " ")

		filter, hasFilter, err := buildFilter(searchFlags.where, searchFlags.filter)
		if err != nil {
			return err
		}
		weights := index.Weights{
			Vector:   searchFlags.vectorWeight,
			Phonetic: searchFlags.phoneticWeight,
			RRF:      searchFlags.rrfK,
		}
		if err := weights.Validate(); err != nil {
			return fmt.Errorf("--vector-weight/--phonetic-weight/--rrf-k: %w", err)
		}
		if searchFlags.maxResults < 0 {
			return errors.New("--max must not be negative (0 shows everything)")
		}
		if searchFlags.offset < 0 {
			return errors.New("--offset must not be negative")
		}
		facetFields, err := parseFacetFields(searchFlags.facets)
		if err != nil {
			return err
		}

		if searchFlags.facetTopK < 0 {
			return errors.New("--facet-top must not be negative")
		}
		if searchFlags.sortDesc && searchFlags.sortField == "" {
			return errors.New("--desc needs --sort")
		}
		if searchFlags.showAll && cmd.Flags().Changed("min-relevance") {
			return errors.New("give --all or --min-relevance, not both")
		}
		if searchFlags.json && len(facetFields) > 0 {
			return errors.New("--json cannot be combined with --facets")
		}
		if searchFlags.json && searchFlags.explain {
			return errors.New("--json cannot be combined with --explain")
		}

		if err := requireIndex(); err != nil {
			return err
		}

		dbOpts := []zenith.Option{zenith.WithReadOnly()}
		if searchFlags.rerank {
			dbOpts = append(dbOpts, zenith.WithReranker(true), zenith.WithModelsDir(modelsDir()))
			if searchFlags.rerankModel != "" {
				dbOpts = append(dbOpts, zenith.WithRerankerModel(searchFlags.rerankModel))
			}
		}
		db, alog, teardown, err := buildDB(dbOpts...)
		if err != nil {
			return err
		}
		defer teardown()

		if query == "" {
			if hasFilter {
				return errors.New("--where/--filter need a query: corpus-wide facets count every document")
			}
			printHeader("facets", strings.Join(facetFields, ", "))
			facets, err := db.Facets(facetFields, searchFlags.facetTopK)
			if err != nil {
				return fmt.Errorf("facets: %w", err)
			}
			printFacets(facetFields, facets)
			return nil
		}

		if !searchFlags.json {
			printHeader("search", fmt.Sprintf("%q", query))
		}

		ctx := context.Background()
		start := time.Now()
		// 1000 is the engine's candidate cap: facets and the "N of M" total
		// describe every candidate, then --offset/--max pick the page.
		opts := []zenith.SearchOption{zenith.Limit(1000), zenith.WithWeights(weights.Vector, weights.Phonetic, weights.RRF)}
		if hasFilter {
			opts = append(opts, zenith.WithFilter(filter))
		}
		if searchFlags.sortField != "" {
			opts = append(opts, zenith.SortBy(searchFlags.sortField, searchFlags.sortDesc))
		}
		if searchFlags.explain {
			opts = append(opts, zenith.Explain())
		}
		if !searchFlags.showAll && searchFlags.minRelevance > 0 {
			opts = append(opts, zenith.MinRelevance(searchFlags.minRelevance))
		}
		results, facets, err := db.SearchWithFacets(ctx, query, facetFields, searchFlags.facetTopK, opts...)
		if err != nil {
			return fmt.Errorf("search: %w", err)
		}
		// Before paging, so that hidden results do not shrink the page.
		want := 0 // no page limit
		if searchFlags.maxResults > 0 {
			want = searchFlags.offset + searchFlags.maxResults
		}
		results, hidden := dropGone(results, want, goneResult(db))
		alog.Log("SEARCH", fmt.Sprintf("%q → %d results", query, len(results)))
		elapsed := time.Since(start)
		if hidden > 0 && !searchFlags.json {
			fmt.Printf("  %s  %d result%s hidden (of those checked): file not found. If the files are really gone, 'zenith prune' removes them\n\n",
				yellow("!"), hidden, plural(int64(hidden)))
		}

		total := len(results)
		page := pageOf(results, searchFlags.offset, searchFlags.maxResults)
		if searchFlags.json {
			out := searchJSONOutput{
				Results: make([]searchJSONResult, 0, len(page)),
				Total:   total,
			}
			for _, r := range page {
				text, _, err := db.Get(r.ID)
				if err != nil {
					return fmt.Errorf("read %s: %w", r.ID, err)
				}
				out.Results = append(out.Results, searchJSONResult{
					ID:        r.ID,
					Relevance: r.Relevance,
					Text:      text,
				})
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			return enc.Encode(out)
		}
		if len(page) == 0 {
			if total == 0 && hidden == 0 && !searchFlags.showAll && searchFlags.minRelevance > 0 {
				fmt.Println(dim("  nothing relevant found"))
				fmt.Println(dim("  (--all shows the closest weak matches)"))
			} else if total == 0 {
				fmt.Println(dim("  no results"))
			} else {
				fmt.Println(dim(fmt.Sprintf("  no results past offset %d (%d total)", searchFlags.offset, total)))
			}
			fmt.Println()
			printFacets(facetFields, facets)
			return nil
		}

		printDivider()
		for i, r := range page {
			printResult(searchFlags.offset+i+1, r.ID, r.Relevance, 1)
			if text, found, _ := db.Get(r.ID); found {
				if sn := snippet(text, query, 14, 96); sn != "" {
					fmt.Println("     ", dim(sn))
				}
			}
			if r.Signals != nil {
				printExplain(r.Signals)
			}
		}
		printDivider()
		printFacets(facetFields, facets)

		printFooter(
			fmt.Sprintf("%d of %d result%s", len(page), total, plural(int64(total))),
			elapsed.Round(time.Millisecond).String(),
		)
		return nil
	},
}

// goneResult reports whether a result came from a file that has been deleted.
// Only a result whose "source" attribute names the file in its id came from
// one: a caller's own id may merely look like a path.
func goneResult(db *zenith.DB) func(id string) bool {
	seen := map[string]bool{} // one file has many passages; stat it once
	cached := func(p string) bool {
		v, ok := seen[p]
		if !ok {
			v = pathExists(p)
			seen[p] = v
		}
		return v
	}
	return func(id string) bool {
		attrs, err := db.GetAttrs(id)
		source, _ := attrs["source"].(string)
		if err != nil || source == "" || (id != source && !strings.HasPrefix(id, source+"#")) {
			return false
		}
		return reconcile.Gone(id, cached)
	}
}

// dropGone leaves out results whose file has been deleted. It looks at results
// in order only until want of them are kept (0: all of them), since each look
// at a dead network share can take many seconds; the rest are returned
// unchecked, and hidden counts those left out of the ones checked. It only
// filters what is shown: removing documents is left to `zenith prune`.
func dropGone(results []zenith.Result, want int, gone func(id string) bool) (kept []zenith.Result, hidden int) {
	kept = make([]zenith.Result, 0, len(results))
	for i, r := range results {
		if want > 0 && len(kept) == want {
			return append(kept, results[i:]...), hidden
		}
		if gone(r.ID) {
			hidden++
			continue
		}
		kept = append(kept, r)
	}
	return kept, hidden
}

// pageOf returns results[offset : offset+max] clamped to the slice; max <= 0
// means "everything after offset".
func pageOf[T any](results []T, offset, max int) []T {
	if offset >= len(results) {
		return nil
	}
	results = results[offset:]
	if max > 0 && max < len(results) {
		results = results[:max]
	}
	return results
}

// parseFacetFields flattens repeated/comma-separated --facets values.
func parseFacetFields(flags []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, f := range flags {
		for _, name := range strings.Split(f, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				return nil, fmt.Errorf("--facets %q: empty field name", f)
			}
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	return out, nil
}

// printExplain prints the raw evidence behind one result (from --explain).
func printExplain(h *zenith.Signals) {
	if h.RerankSkipped {
		fmt.Println("      rerank skipped: --explain shows the order before reranking")
	}
	var terms []string
	for _, t := range h.Terms {
		switch {
		case t.Synonym:
			terms = append(terms, fmt.Sprintf("%s→%s (synonym)", t.Term, t.Matched))
		case t.Dist > 0:
			terms = append(terms, fmt.Sprintf("%s→%s (edit %d)", t.Term, t.Matched, t.Dist))
		default:
			terms = append(terms, t.Term)
		}
	}
	if len(terms) == 0 {
		terms = []string{"none"}
	}
	fmt.Printf("      %s\n", muted(fmt.Sprintf("bm25 %.3f · cosine %.3f · terms: %s",
		h.Lexical, h.Semantic, strings.Join(terms, ", "))))
}

// printFacets prints each requested field's value counts.
func printFacets(fields []string, facets zenith.Facets) {
	if len(fields) == 0 {
		return
	}
	for _, f := range fields {
		fmt.Printf("  %s\n", bold(f))
		list := facets[f]
		if len(list) == 0 {
			fmt.Printf("    %s\n", dim("(no values)"))
			continue
		}
		for _, c := range list {
			fmt.Printf("    %-32s %s\n", formatAttrValue(c.Value), muted(strconv.Itoa(c.Count)))
		}
	}
	fmt.Println()
}

// formatAttrValue renders a scalar attribute value for display.
func formatAttrValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	}
	return fmt.Sprint(v)
}

func init() {
	addEngineFlags(searchCmd)
	searchCmd.Flags().IntVarP(&searchFlags.maxResults, "max", "n", 10, "Maximum results to display")
	searchCmd.Flags().Float64Var(&searchFlags.minRelevance, "min-relevance", 0.5, "Hide results whose relevance (0-1) is below this; the figure shown is how likely the result actually answers the query")
	searchCmd.Flags().BoolVar(&searchFlags.showAll, "all", false, "Show every candidate, including weak matches (same as --min-relevance 0)")
	searchCmd.Flags().IntVar(&searchFlags.offset, "offset", 0, "Skip this many results from the top (pagination; applied after --sort)")
	searchCmd.Flags().StringArrayVar(&searchFlags.where, "where", nil,
		"Only documents whose attribute matches: key=value, key!=value, key>=n, key<=n (repeatable; all must hold)")
	searchCmd.Flags().StringVar(&searchFlags.filter, "filter", "",
		`Only documents matching a JSON filter, e.g. '{"op":"or","args":[{"op":"eq","field":"lang","value":"en"},{"op":"exists","field":"pinned"}]}'`)
	searchCmd.Flags().BoolVar(&searchFlags.rerank, "rerank", false,
		"Rerank the top candidates with a cross-encoder (needs: zenith models pull ms-marco-MiniLM-L-6-v2)")
	searchCmd.Flags().StringVar(&searchFlags.rerankModel, "rerank-model", "",
		"Reranker model id from `zenith models list --rerankers` (default: ms-marco-MiniLM-L-6-v2)")
	searchCmd.Flags().StringVar(&searchFlags.sortField, "sort", "",
		"Order results by this attribute instead of score (documents missing it sort last)")
	searchCmd.Flags().BoolVar(&searchFlags.sortDesc, "desc", false, "With --sort: descending order")
	searchCmd.Flags().BoolVar(&searchFlags.explain, "explain", false,
		"Show the raw evidence behind each result: BM25, cosine similarity and matched terms")
	searchCmd.Flags().Float64Var(&searchFlags.vectorWeight, "vector-weight", 0,
		"Override the RRF weight of the semantic list for this query (0 = engine default)")
	searchCmd.Flags().Float64Var(&searchFlags.phoneticWeight, "phonetic-weight", 0,
		"Override the per-match phonetic weight for this query (0 = engine default)")
	searchCmd.Flags().Float64Var(&searchFlags.rrfK, "rrf-k", 0,
		"Override the RRF k constant for this query (0 = engine default)")
	searchCmd.Flags().StringSliceVar(&searchFlags.facets, "facets", nil,
		"Count attribute values over all matches, e.g. --facets lang,tags (with no query: over every document)")
	searchCmd.Flags().IntVar(&searchFlags.facetTopK, "facet-top", 10, "With --facets: values shown per field (0 = all)")
	searchCmd.Flags().BoolVar(&searchFlags.json, "json", false, "Print results as a single JSON object (results with id, relevance, text, and total count; incompatible with --facets and --explain)")
}
