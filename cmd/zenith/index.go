package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
	"github.com/shramanb113/ZENITH/pkg/zenith"
	"github.com/spf13/cobra"
)

var indexFlags struct {
	attrs []string
}

var indexCmd = &cobra.Command{
	Use:   "index <directory>",
	Short: "Bulk-index all supported files in a directory",
	Long: `Recursively walks <directory>, extracts text from each supported file,
and adds it to the local index (zenith.db). Running index twice on the same
directory is safe — documents are re-indexed idempotently.

Supported formats:
  .txt .md .log .csv .json .yaml .yml  — raw text
  .go                                  — AST-extracted identifiers + comments
  .py .ts .js .jsx .tsx .rs .java .c   — raw source
  .html .htm                           — tag-stripped visible text`,

	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()
		dir := args[0]

		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return fmt.Errorf("not a directory: %s", dir)
		}

		attrs, err := parseAttrs(indexFlags.attrs)
		if err != nil {
			return err
		}

		printHeader("index", dir)

		db, alog, teardown, err := buildDB()
		if err != nil {
			return fmt.Errorf("engine init: %w", err)
		}
		defer teardown()

		// Wrap the indexer to count files as they are processed.
		var count atomic.Int64
		zattrs := zenith.Attrs(index.AttrsToAny(attrs))
		counted := &countingIndexer{inner: dbIndexer{db: db, attrs: zattrs}, n: &count}

		w, err := crawler.NewWatcher(counted, alog)
		if err != nil {
			return err
		}
		defer w.Close()

		registerFileIndexers(w, dbFileIndexer{db: db, attrs: zattrs, log: alog})

		w.SetOnFileIndexed(func(path string) {
			n := count.Add(1)
			printProgress(n, filepath.Base(path))
		})

		// Content-hash deduplication: skip files unchanged since the last run.
		if fi, err := fileindex.Open(effectiveFileHashPath()); err == nil {
			w.SetSkipFile(fi.IsUpToDate)
			w.SetAfterFile(func(path string) { _ = fi.Mark(path) })
			defer fi.Save()
		}

		start := time.Now()
		ctx := context.Background()
		if err := w.IndexDir(ctx, dir); err != nil {
			clearProgress()
			return fmt.Errorf("index: %w", err)
		}

		clearProgress()
		elapsed := time.Since(start)
		n := count.Load()

		printDivider()
		printFooter(
			fmt.Sprintf("%d file%s indexed", n, plural(n)),
			elapsed.Round(time.Millisecond).String(),
		)
		return nil
	},
}

func init() {
	addEngineFlags(indexCmd)
	indexCmd.Flags().StringArrayVar(&indexFlags.attrs, "attr", nil,
		"Attach metadata to every indexed document: key=value or key=[a,b,c] for an array (repeatable), e.g. --attr tenant=acme --attr year=2024 --attr tags=[go,search]. Search with --where / --filter")
}

// ─── helpers ──────────────────────────────────────────────────────────────────

type countingIndexer struct {
	inner crawler.Indexer
	n     *atomic.Int64
}

func (c *countingIndexer) Add(ctx context.Context, id, text string) error {
	err := c.inner.Add(ctx, id, text)
	if err == nil {
		n := c.n.Add(1)
		printProgress(n, filepath.Base(id))
	}
	return err
}

func (c *countingIndexer) Remove(ctx context.Context, id string) error {
	return c.inner.Remove(ctx, id)
}

// RemoveByIDPrefix passes through so the watcher can clear a file's chunks.
func (c *countingIndexer) RemoveByIDPrefix(ctx context.Context, prefix string) (int, error) {
	if pr, ok := c.inner.(crawler.PrefixRemover); ok {
		return pr.RemoveByIDPrefix(ctx, prefix)
	}
	return 0, nil
}

func plural(n int64) string {
	if n == 1 {
		return ""
	}
	return "s"
}
