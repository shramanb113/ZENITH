package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
	"github.com/shramanb113/ZENITH/internal/ingest/remote"
	"github.com/shramanb113/ZENITH/pkg/zenith"
	"github.com/spf13/cobra"
)

var indexFlags struct {
	attrs []string
	ref   string
}

var indexCmd = &cobra.Command{
	Use:   "index <directory | URL>",
	Short: "Bulk-index all supported files in a directory, git repository or bucket",
	Long: `Recursively walks <directory>, extracts text from each supported file,
and adds it to the local index (zenith.db). Running index twice on the same
directory is safe — documents are re-indexed idempotently.

An address is first copied into ~/.zenith/sources by your own tool, with your
own login, and then indexed the same way. Running it again brings the copy up to
date, deletions included.
  https://, ssh://, user@host:path       git (--ref picks a branch or tag)
  s3://bucket/folder                     aws
  gs://bucket/folder                     gsutil
  https://ACCOUNT.blob.core.windows.net/CONTAINER   azcopy

Supported formats:
  .txt .md .rst .log .csv .json .yaml .yml — raw text
  .go                                  — AST-extracted identifiers + comments
  .py .ts .js .jsx .tsx .rs .java .c .cpp .h — raw source
  .html .htm                           — tag-stripped visible text
  .pdf .docx                           — document text
  .jpg .png .gif .bmp .webp .tiff      — file name; text too in OCR builds`,

	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()
		dir := args[0]

		isURL := remote.IsURL(dir)
		shown := dir
		if isURL {
			// Checked before anything is printed: an address may hold a password.
			if err := remote.Check(dir); err != nil {
				return fmt.Errorf("index: %w", err)
			}
			shown = remote.Redact(dir)
		} else {
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				return fmt.Errorf("not a directory: %s", dir)
			}
			if indexFlags.ref != "" {
				return errors.New("--ref only applies to a git URL")
			}
		}

		attrs, err := parseAttrs(indexFlags.attrs)
		if err != nil {
			return err
		}

		printHeader("index", shown)

		followOllamaIndex(cliFlags.dbPath)
		if err := preflightEmbedder(context.Background()); err != nil {
			return err
		}

		// Fetched before the index is opened, so it is not held locked while
		// the network is waited for.
		if isURL {
			fctx, fstop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			fmt.Println("  fetching…")
			// The copy is held until it is indexed, so that another run cannot
			// check out another branch under this one.
			held, release, err := remote.FetchHeld(fctx, dir, remote.Options{Root: zenithDataPath("sources"), Ref: indexFlags.ref})
			fstop()
			if err != nil {
				return fmt.Errorf("index: %w", err)
			}
			defer release()
			dir = held
			fmt.Printf("  files are in %s\n", dir)
		}

		db, alog, teardown, err := buildDB()
		if err != nil {
			return err
		}
		defer teardown()

		zattrs := zenith.Attrs(index.AttrsToAny(attrs))
		hashes, _ := fileindex.Open(effectiveFileHashPath())
		if hashes != nil {
			defer hashes.Save()
			if n := hashes.Outdated(); n > 0 {
				fmt.Printf("  %s  chunk layout changed: re-indexing %d file%s once\n", yellow("!"), n, plural(int64(n)))
			}
		}

		// Stopped with Ctrl-C, what is indexed so far is saved, not lost.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		context.AfterFunc(ctx, stop) // a second Ctrl-C ends it at once

		start := time.Now()
		sum, err := indexDirectory(ctx, db, alog, dir, zattrs, hashes,
			func(n int64, path string) { printProgress(n, filepath.Base(path)) })
		clearProgress()
		if ctx.Err() != nil {
			return errors.New("index: stopped; the files indexed so far are saved, run the command again to finish")
		}
		if err != nil {
			return fmt.Errorf("index: %w", err)
		}
		printIndexSummary(sum, time.Since(start))
		if sum.Failed > 0 && isRemoteKind(cliFlags.embedder) {
			return fmt.Errorf("index: %d file(s) were not indexed; run again once the embedding model answers", sum.Failed)
		}
		return nil
	},
}

func init() {
	addEngineFlags(indexCmd)
	indexCmd.Flags().StringVar(&indexFlags.ref, "ref", "", "Branch or tag to index when the argument is a git URL (default: the repository's default branch)")
	indexCmd.Flags().StringArrayVar(&indexFlags.attrs, "attr", nil,
		"Attach metadata to every indexed document: key=value or key=[a,b,c] for an array (repeatable), e.g. --attr tenant=acme --attr year=2024 --attr tags=[go,search]. Search with --where / --filter")
}

// ─── helpers ──────────────────────────────────────────────────────────────────

type countingIndexer struct {
	inner crawler.Indexer
	n     *atomic.Int64
	quiet bool
	onAdd func(n int64, path string)
}

func (c *countingIndexer) Add(ctx context.Context, id, text string) error {
	err := c.inner.Add(ctx, id, text)
	if err == nil {
		n := c.n.Add(1)
		if c.onAdd != nil {
			c.onAdd(n, id)
		}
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
