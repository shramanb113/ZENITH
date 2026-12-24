package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"strings"
	"syscall"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	_ "github.com/shramanb113/ZENITH/internal/ingest/crawler/winrecurse" // rename watched folders on Windows
	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
	"github.com/shramanb113/ZENITH/internal/ingest/reconcile"
	"github.com/shramanb113/ZENITH/internal/ingest/watchlist"
	"github.com/shramanb113/ZENITH/internal/serve/autostart"
	"github.com/shramanb113/ZENITH/internal/serve/boot"
	"github.com/shramanb113/ZENITH/pkg/zenith"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// ── parent ─────────────────────────────────────────────────────────────────────

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Manage persistent directory watching and OS boot auto-start",
	Long: `watch manages a persistent list of directories to keep indexed in real time.
File changes (create, modify, rename, delete) are detected immediately and
re-indexed without manual intervention.

Quick start:
  zenith watch add ~/Documents       # register a directory
  zenith watch install               # auto-start on every boot
  zenith watch start                 # start watching now (also runs at boot)

Subcommands:
  add        Add a directory to the watchlist
  remove     Remove a directory from the watchlist
  list       Show the current watchlist
  start      Watch all directories in the watchlist (blocking)
  run        One-shot watch of a single directory (not saved)
  install    Register OS boot auto-start
  uninstall  Remove OS boot auto-start`,
}

// ── watch add ─────────────────────────────────────────────────────────────────

var watchAddCmd = &cobra.Command{
	Use:   "add <directory>",
	Short: "Add a directory to the persistent watchlist",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := watchlist.Add(args[0]); err != nil {
			return err
		}
		abs, _ := filepath.Abs(args[0])
		fmt.Printf("\n  %s  %s\n", green("✓"), abs)
		fmt.Printf("  %s\n\n", dim("Run 'zenith watch start' to begin watching."))
		return nil
	},
}

// ── watch remove ──────────────────────────────────────────────────────────────

var watchRemoveCmd = &cobra.Command{
	Use:   "remove <directory>",
	Short: "Remove a directory from the watchlist",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := watchlist.Remove(args[0]); err != nil {
			return err
		}
		abs, _ := filepath.Abs(args[0])
		fmt.Printf("\n  %s  removed: %s\n\n", green("✓"), abs)
		return nil
	},
}

// ── watch list ────────────────────────────────────────────────────────────────

var watchListCmd = &cobra.Command{
	Use:   "list",
	Short: "Show all directories in the watchlist",
	RunE: func(cmd *cobra.Command, args []string) error {
		dirs, err := watchlist.Load()
		if err != nil {
			return err
		}
		if len(dirs) == 0 {
			fmt.Println("\n  Watchlist is empty.")
			fmt.Println(dim("  Add a directory with: zenith watch add <directory>"))
			fmt.Println()
			return nil
		}
		fmt.Printf("\n  %s\n\n", bold("Watched directories"))
		for i, d := range dirs {
			fmt.Printf("  %s  %s\n", dim(fmt.Sprintf("%2d", i+1)), d)
		}
		fmt.Println()
		return nil
	},
}

// ── watch start ───────────────────────────────────────────────────────────────

var watchStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start watching all directories in the watchlist (blocking)",
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()

		dirs, err := watchlist.Load()
		if err != nil {
			return err
		}

		var valid []string
		for _, d := range dirs {
			if info, err := os.Stat(d); err == nil && info.IsDir() {
				valid = append(valid, d)
			} else {
				fmt.Printf("  %s  skipping missing directory: %s\n", yellow("!"), d)
			}
		}

		if len(valid) == 0 {
			fmt.Println("\n  No valid directories to watch.")
			fmt.Println(dim("  Add one with: zenith watch add <directory>"))
			fmt.Println()
			return nil
		}

		db, alog, teardown, err := buildDB(zenith.WithCheckpointInterval(boot.LiveCheckpoint))
		if err != nil {
			return fmt.Errorf("engine init: %w", err)
		}
		defer teardown()
		if stale, checked := db.StaleLayout(layoutSample); stale > 0 {
			fmt.Printf("  %s  %d of %d documents are stored in an older layout or lack sentence vectors — run 'zenith index <directory>' once\n",
				yellow("!"), stale, checked)
		}
		if n := syncStale(context.Background(), db, valid); n > 0 {
			fmt.Printf("  %s  dropped %d file%s deleted while nobody was watching\n", yellow("!"), n, plural(int64(n)))
		}

		w, err := crawler.NewWatcher(dbIndexer{db: db}, alog)
		if err != nil {
			return err
		}
		defer w.Close()

		registerFileIndexers(w, dbFileIndexer{db: db, log: alog})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		go func() {
			<-sigCh
			fmt.Println("\n  Shutting down watcher...")
			cancel()
		}()

		pluralSuffix := "ies"
		if len(valid) == 1 {
			pluralSuffix = "y"
		}
		printHeader("watch", fmt.Sprintf("%d director%s", len(valid), pluralSuffix))
		for _, d := range valid {
			fmt.Printf("  %s  %s\n", cc("→", cAccent), muted(d))
		}
		fmt.Printf("\n  %s\n\n", muted("Ctrl-C to stop"))

		return w.WatchMultiple(ctx, valid)
	},
}

// ── watch run ─────────────────────────────────────────────────────────────────

var watchRunFlags struct {
	indexFirst bool
}

var watchRunCmd = &cobra.Command{
	Use:   "run <directory>",
	Short: "One-shot watch of a single directory (not saved to watchlist)",
	Long: `Watches <directory> for file-system events and incrementally re-indexes on changes.
The directory is NOT added to the persistent watchlist.

Use --index-first to bulk-index before watching.
Use 'zenith watch add' + 'zenith watch start' for persistent watching.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		setupLogger()
		dir := args[0]

		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return fmt.Errorf("not a directory: %s", dir)
		}

		db, alog, teardown, err := buildDB(zenith.WithCheckpointInterval(boot.LiveCheckpoint))
		if err != nil {
			return fmt.Errorf("engine init: %w", err)
		}
		defer teardown()
		if n := syncStale(context.Background(), db, []string{dir}); n > 0 {
			fmt.Printf("  %s  dropped %d file%s deleted while nobody was watching\n", yellow("!"), n, plural(int64(n)))
		}

		w, err := crawler.NewWatcher(dbIndexer{db: db}, alog)
		if err != nil {
			return err
		}
		defer w.Close()

		registerFileIndexers(w, dbFileIndexer{db: db, log: alog})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		go func() {
			<-sigCh
			fmt.Println("\n  Shutting down watcher...")
			cancel()
		}()

		if watchRunFlags.indexFirst {
			fmt.Printf("  Bulk-indexing %s ...\n", dir)
			if fi, err := fileindex.Open(effectiveFileHashPath()); err == nil {
				useHashCache(w, db, dir, fi)
				defer fi.Save()
			}
			if err := w.IndexDir(ctx, dir); err != nil {
				return fmt.Errorf("initial index: %w", err)
			}
		}

		printHeader("watch", dir)
		fmt.Printf("  %s\n\n", muted("Ctrl-C to stop"))
		return w.Watch(ctx, dir)
	},
}

// useHashCache makes w skip files under dir whose content has not changed since
// they were last indexed, and forget those whose documents it removes. As in
// indexDirectory, a file is skipped only while the index holds it with the
// sentence vectors it should have.
func useHashCache(w *crawler.Watcher, db *zenith.DB, dir string, hashes *fileindex.Index) {
	held := map[string]bool{}
	if abs, err := filepath.Abs(dir); err == nil {
		held = reconcile.IndexedSources(db, crawler.TrueCase(abs), pathExists)
	}
	var mu sync.Mutex // guards held
	w.SetSkipFile(func(p string) bool {
		mu.Lock()
		ok := held[p]
		mu.Unlock()
		return ok && hashes.IsUpToDate(p) && !db.LacksSentenceVectors(p)
	})
	w.SetAfterFile(func(p string) {
		mu.Lock()
		held[p] = true
		mu.Unlock()
		_ = hashes.Mark(p)
	})
	w.SetAfterRemove(hashes.RemoveTree)
}

// ── watch install ─────────────────────────────────────────────────────────────

var watchInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Register 'zenith watch start' as an OS boot auto-start",
	Long: `Registers 'zenith watch start' to run automatically at user login.

  Windows  — Task Scheduler task "ZenithWatch" (no admin required)
  Linux    — systemd user service ~/.config/systemd/user/zenith-watch.service
  macOS    — launchd agent ~/Library/LaunchAgents/com.zenith.watch.plist

Give it the same --db and embedder flags that open your index, for example
'zenith watch install --embedder ollama'. They are written into the entry. The
API key is not: --embedder api reads ZENITH_EMBED_API_KEY from the environment
the entry starts in.

Run 'zenith watch start' in a separate terminal to begin watching immediately,
or wait for the next login where it will start automatically.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		startArgs, err := autostartArgs(cmd)
		if err != nil {
			return err
		}
		execPath, err := os.Executable()
		if err != nil {
			return fmt.Errorf("could not determine binary path: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
			execPath = resolved
		}

		if err := autostartFn().Install(execPath, startArgs...); err != nil {
			return fmt.Errorf("install failed: %w", err)
		}
		fmt.Printf("\n  %s  auto-start registered\n", green("✓"))
		fmt.Printf("       binary: %s\n", dim(execPath))
		fmt.Printf("\n  %s\n\n", dim("'zenith watch start' will run on every boot."))
		if cliFlags.embedder == embedding.ProviderAPI {
			fmt.Printf("  %s  the API key was not saved. Auto-start reads it only from %s in the\n"+
				"       login environment; a key set in a terminal or shell profile may not reach it,\n"+
				"       and then the watcher cannot open the index.\n\n", yellow("!"), apiKeyEnv)
		}
		return nil
	},
}

// autostartArgs is the flags `watch start` needs after login: those given to
// cmd, with paths made absolute because auto-start runs in another directory.
// It refuses what would leave a secret in the entry, or an index it cannot open.
func autostartArgs(cmd *cobra.Command) ([]string, error) {
	if err := checkRemoteFlags(cliFlags.embedder); err != nil {
		return nil, err
	}
	var name string // what the index would record, for a remote model
	switch cliFlags.embedder {
	case "", "auto", "local", "deterministic":
	case embedding.ProviderOllama, embedding.ProviderAPI:
		r, err := remoteEmbedder(cliFlags.embedder, cliFlags.model)
		if err != nil {
			return nil, err
		}
		name = r.Name()
	default:
		return nil, fmt.Errorf("unknown --embedder %q (want auto, local, ollama, api or deterministic)", cliFlags.embedder)
	}
	info, err := index.Inspect(cliFlags.dbPath)
	if err == nil && info.Embedder != name && (name != "" || isRemoteIdentity(info.Embedder)) {
		return nil, fmt.Errorf("auto-start could not open %s with these flags%s", cliFlags.dbPath, mismatchHint(index.ErrEmbedderMismatch))
	}

	var out []string
	var bad error
	key := strings.TrimSpace(os.Getenv(apiKeyEnv))
	cmd.Flags().Visit(func(f *pflag.Flag) {
		v := f.Value.String()
		switch f.Name {
		case "ollama-url", "ollama-model":
			if cliFlags.embedder != embedding.ProviderOllama {
				return // ignored, and not checked for secrets
			}
		case "db", "fst", "storage-dir":
			if v != "" {
				abs, err := filepath.Abs(v)
				if err != nil {
					bad = err
					return
				}
				v = abs
			}
		}
		// The values are not quoted in these errors: they hold the secret.
		if key != "" && strings.Contains(v, key) {
			bad = fmt.Errorf("--%s holds the API key; it is read only from %s", f.Name, apiKeyEnv)
			return
		}
		if f.Name == "query-cache-redis-addr" && strings.Contains(v, "@") {
			bad = fmt.Errorf("--%s holds credentials, which auto-start would save in plain text", f.Name)
			return
		}
		out = append(out, "--"+f.Name+"="+v)
	})
	if bad != nil {
		return nil, bad
	}
	return out, nil
}

// ── watch uninstall ───────────────────────────────────────────────────────────

var watchUninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Remove the OS boot auto-start entry",
	RunE: func(cmd *cobra.Command, args []string) error {
		mgr := autostart.New()
		if err := mgr.Uninstall(); err != nil {
			return fmt.Errorf("uninstall failed: %w", err)
		}
		fmt.Printf("\n  %s  auto-start removed\n\n", green("✓"))
		return nil
	},
}

// ── init ──────────────────────────────────────────────────────────────────────

func init() {
	watchCmd.AddCommand(
		watchAddCmd,
		watchRemoveCmd,
		watchListCmd,
		watchStartCmd,
		watchRunCmd,
		watchInstallCmd,
		watchUninstallCmd,
	)
	addEngineFlags(watchStartCmd)
	addEngineFlags(watchRunCmd)
	addEngineFlags(watchInstallCmd)
	watchRunCmd.Flags().BoolVar(&watchRunFlags.indexFirst, "index-first", false,
		"Bulk-index directory before starting the watcher")
}
