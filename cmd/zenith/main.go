package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var version = "dev" // overridden by goreleaser via -ldflags

var rootCmd = &cobra.Command{
	Use:   "zenith",
	Short: "Local-first semantic search engine",
	Long: `ZENITH — local-first hybrid search engine written from scratch in Go.

Engine architecture:
  [Crawler] → [Analyzer] → [Embedder] → [Index + write-ahead log]
  (fsnotify)   (FST fuzzy)  (ONNX/local) (segments, crash-safe)

Hybrid ranking:
  Lexical  BM25 + TF-IDF + Porter stemming + edge n-grams
  Fuzzy    Levenshtein automaton over an FST, plus phonetic matching
  Semantic vector cosine via embedded ONNX model
  Fusion   Reciprocal Rank Fusion (RRF)`,
}

func init() {
	rootCmd.SilenceErrors = true
	rootCmd.SilenceUsage = true
	// No setup gate — the embedded model requires no installation step.
}

func main() {
	autoMigrate() // one-time cleanup of Python nerve artifacts on upgrade
	rootCmd.AddCommand(indexCmd, searchCmd, watchCmd, serveCmd, versionCmd, installCmd, uninstallCmd, doctorCmd, updateCmd, logCmd, setupCmd, uiCmd, migrateCmd, compactCmd, recoverCmd, modelsCmd, txnCmd, storageCmd, suggestCmd, statusCmd, lsCmd, pruneCmd, rmCmd)

	refuseStrayArgs(rootCmd)

	err := rootCmd.Execute()
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// refuseStrayArgs makes every command that did not say what arguments it takes
// take none, rather than ignore what it is given.
func refuseStrayArgs(c *cobra.Command) {
	if c.Args == nil && c.Runnable() {
		c.Args = cobra.NoArgs
	}
	for _, sub := range c.Commands() {
		refuseStrayArgs(sub)
	}
}
