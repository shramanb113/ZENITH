package main

// manage.go — seeing and tidying what an index holds: status, ls, prune, rm.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
	"github.com/shramanb113/ZENITH/internal/ingest/reconcile"
	"github.com/shramanb113/ZENITH/pkg/zenith"
	"github.com/spf13/cobra"
)

// statusInfo is what `zenith status` reports.
type statusInfo struct {
	Documents    int
	Files        int // distinct files the documents come from
	MissingFiles int // of those, files that no longer exist
	DiskBytes    int64
	DiskFiles    int
	Semantic     bool
	LegacyLeft   []string // retired journals still on disk
}

func collectStatus(db *zenith.DB) statusInfo {
	st := statusInfo{Documents: db.Count(), Semantic: db.Semantic()}
	for _, s := range reconcile.Sources(db, "", pathExists) {
		st.Files++
		if !s.Exists {
			st.MissingFiles++
		}
	}
	st.DiskBytes, st.DiskFiles = diskUse(cliFlags.dbPath)
	if matches, _ := filepath.Glob(effectiveStorageDir() + ".imported*"); len(matches) > 0 {
		st.LegacyLeft = matches
	}
	return st
}

// diskUse sums the size of every file that belongs to the index at dbPath:
// the manifest, its segments, the log, the vocabulary and the vector graph.
func diskUse(dbPath string) (bytes int64, files int) {
	matches, _ := filepath.Glob(dbPath + "*")
	for _, m := range matches {
		fi, err := os.Stat(m)
		if err != nil {
			continue
		}
		if fi.IsDir() {
			continue
		}
		bytes += fi.Size()
		files++
	}
	return bytes, files
}

func humanBytes(n int64) string {
	const k = 1024
	switch {
	case n >= k*k*k:
		return fmt.Sprintf("%.1f GB", float64(n)/(k*k*k))
	case n >= k*k:
		return fmt.Sprintf("%.1f MB", float64(n)/(k*k))
	case n >= k:
		return fmt.Sprintf("%.1f KB", float64(n)/k)
	}
	return fmt.Sprintf("%d B", n)
}

func formatStatus(s statusInfo) string {
	var b strings.Builder
	mode := "keyword + typo + phonetic only (no embedding model)"
	if s.Semantic {
		mode = "keyword + typo + phonetic + semantic"
	}
	fmt.Fprintf(&b, "  index      %s\n", cliFlags.dbPath)
	fmt.Fprintf(&b, "  holds      %d documents from %d file%s\n", s.Documents, s.Files, plural(int64(s.Files)))
	fmt.Fprintf(&b, "  on disk    %s in %d file%s\n", humanBytes(s.DiskBytes), s.DiskFiles, plural(int64(s.DiskFiles)))
	fmt.Fprintf(&b, "  search     %s\n", mode)
	if s.MissingFiles > 0 {
		fmt.Fprintf(&b, "\n  %s  %d file%s no longer on disk but still indexed (missing)\n", yellow("!"), s.MissingFiles, plural(int64(s.MissingFiles)))
		fmt.Fprintf(&b, "     fix with: %s\n", bold("zenith prune"))
	} else {
		fmt.Fprintf(&b, "\n  %s  index matches the files it was built from\n", green("✓"))
	}
	for _, p := range s.LegacyLeft {
		fmt.Fprintf(&b, "  %s  old journal kept at %s (safe to delete once you have checked the index)\n", dim("·"), p)
	}
	return b.String()
}

// pruneIndex removes every document whose source file has vanished and forgets
// those files in the content-hash cache.
func pruneIndex(ctx context.Context, db *zenith.DB, hashes *fileindex.Index, dryRun bool) (reconcile.Result, error) {
	var st reconcile.Store = db
	if dryRun {
		st = previewStore{db}
	}
	res, err := reconcile.SweepAll(ctx, st, pathExists)
	if err != nil {
		return res, err
	}
	if hashes != nil && !dryRun {
		for _, g := range res.GoneSources {
			hashes.Remove(g)
		}
	}
	return res, nil
}

func pruneSummary(docs, files int, dryRun bool) string {
	verb := "removed"
	if dryRun {
		verb = "would remove"
	}
	return fmt.Sprintf("%s %d document%s of %d vanished file%s", verb, docs, plural(int64(docs)), files, plural(int64(files)))
}

// previewStore lets a sweep find what it would delete without deleting it.
type previewStore struct{ *zenith.DB }

func (previewStore) RemoveBatch(context.Context, []string) error { return nil }

// removeTarget removes the document with id target and, when target is a file
// path, every chunk of that file ("<target>#..."). It returns how many
// documents went, and an error when nothing matched.
func removeTarget(ctx context.Context, db *zenith.DB, hashes *fileindex.Index, target string) (int, error) {
	ids := db.IDs(target + "#")
	if _, found, _ := db.Get(target); found {
		ids = append(ids, target)
	}
	if len(ids) == 0 {
		return 0, fmt.Errorf("%q is not in the index (try `zenith ls`)", target)
	}
	if err := db.RemoveBatch(ctx, ids); err != nil {
		return 0, err
	}
	if hashes != nil {
		hashes.Remove(target)
	}
	return len(ids), nil
}

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show what the index holds, what is stale, and what it costs on disk",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()
		if err := requireIndex(); err != nil {
			return err
		}
		db, _, teardown, err := buildDB(zenith.WithReadOnly())
		if err != nil {
			return err
		}
		defer teardown()
		printHeader("status", cliFlags.dbPath)
		fmt.Print(formatStatus(collectStatus(db)))
		fmt.Println()
		return nil
	},
}

var lsFlags struct{ missing bool }

var lsCmd = &cobra.Command{
	Use:   "ls [path-prefix]",
	Short: "List the files in the index with their document counts",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()
		if err := requireIndex(); err != nil {
			return err
		}
		db, _, teardown, err := buildDB(zenith.WithReadOnly())
		if err != nil {
			return err
		}
		defer teardown()
		prefix := ""
		if len(args) == 1 {
			prefix = args[0]
		}
		srcs := reconcile.Sources(db, prefix, pathExists)
		sort.SliceStable(srcs, func(i, j int) bool { return srcs[i].Path < srcs[j].Path })
		shown := 0
		for _, s := range srcs {
			if lsFlags.missing && s.Exists {
				continue
			}
			flag := "  "
			if !s.Exists {
				flag = yellow("! ")
			}
			fmt.Printf("  %s%-6s %s\n", flag, fmt.Sprintf("%d doc%s", s.Docs, plural(int64(s.Docs))), s.Path)
			shown++
		}
		if shown == 0 {
			fmt.Println(dim("  nothing indexed under that path"))
		}
		return nil
	},
}

var pruneFlags struct{ dryRun bool }

var pruneCmd = &cobra.Command{
	Use:   "prune",
	Short: "Remove documents whose files no longer exist",
	Long: `Remove documents whose files no longer exist.

On Linux and macOS, files on a drive or share that is not mounted look deleted.
Run "zenith prune --dry-run" first to see what would be removed.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()
		if err := requireIndex(); err != nil {
			return err
		}
		db, _, teardown, err := buildDB()
		if err != nil {
			return err
		}
		defer teardown()
		hashes, _ := fileindex.Open(effectiveFileHashPath())
		if hashes != nil {
			defer hashes.Save()
		}
		res, err := pruneIndex(context.Background(), db, hashes, pruneFlags.dryRun)
		if err != nil {
			return err
		}
		printHeader("prune", cliFlags.dbPath)
		if len(res.GoneSources) == 0 {
			fmt.Printf("  %s  nothing to remove, the index matches the files on disk\n\n", green("✓"))
			return nil
		}
		fmt.Printf("  %s  %s\n", green("✓"), pruneSummary(res.RemovedDocs, len(res.GoneSources), pruneFlags.dryRun))
		verb := "removed"
		if pruneFlags.dryRun {
			verb = "gone"
		}
		listShort(verb, res.GoneSources, 8, func(s string) string { return s })
		fmt.Println()
		return nil
	},
}

var rmCmd = &cobra.Command{
	Use:   "rm <file-path | document-id>...",
	Short: "Remove files (all their chunks) or documents from the index",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()
		if err := requireIndex(); err != nil {
			return err
		}
		db, _, teardown, err := buildDB()
		if err != nil {
			return err
		}
		defer teardown()
		hashes, _ := fileindex.Open(effectiveFileHashPath())
		if hashes != nil {
			defer hashes.Save()
		}
		total, failed := 0, 0
		for _, a := range args {
			target := a
			// Read a as a path only when a file is really there: ids such as
			// URLs are not valid file names, which is not "does not exist".
			if abs, err := filepath.Abs(a); err == nil {
				if _, err := os.Stat(abs); err == nil {
					target = crawler.TrueCase(abs)
				}
			}
			n, err := removeTarget(context.Background(), db, hashes, target)
			if err != nil {
				fmt.Printf("  %s  %v\n", yellow("!"), err)
				failed++
				continue
			}
			total += n
			fmt.Printf("  %s  removed %d document%s for %s\n", green("✓"), n, plural(int64(n)), a)
		}
		if failed > 0 {
			return fmt.Errorf("%d of %d not removed", failed, len(args))
		}
		return nil
	},
}

func init() {
	for _, c := range []*cobra.Command{statusCmd, lsCmd, pruneCmd, rmCmd} {
		addEngineFlags(c)
	}
	pruneCmd.Flags().BoolVar(&pruneFlags.dryRun, "dry-run", false, "Show what would be removed without removing anything")
	lsCmd.Flags().BoolVar(&lsFlags.missing, "missing", false, "Only files that are no longer on disk")
}
