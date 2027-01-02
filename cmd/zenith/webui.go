package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/shramanb113/ZENITH/internal/panics"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/webui"
	"github.com/spf13/cobra"
)

type uiOptions struct {
	port        string
	collections string
	noOpen      bool
	open        func(url string) error
	out         io.Writer
}

var uiFlags uiOptions

var uiCmd = &cobra.Command{
	Use:   "ui",
	Short: "Open the search dashboard in a browser",
	Long: `Starts a dashboard on this machine and opens it in the browser: ask a
question of a collection, see the passages with their file and lines, and add
folders. It searches the same collections as zenith serve --http
(--collections-dir). For the collections of zenith-mcp, pass its folder,
~/.zenith/mcp-collections by default.

It listens on 127.0.0.1 only, and only the link it prints lets a browser in: the
link holds a secret made for this run, so do not pass it on. Stop it with
Ctrl-C.`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		setupLogger()
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		o := uiFlags
		o.open, o.out = openBrowser, cmd.OutOrStdout()
		return runUI(ctx, o)
	},
}

func init() {
	addEngineFlags(uiCmd)
	// The dashboard searches collections, not the --db index.
	for _, name := range []string{"db", "fst", "storage-dir"} {
		_ = uiCmd.Flags().MarkHidden(name)
	}
	uiCmd.Flags().StringVar(&uiFlags.port, "port", "7710", "Port on 127.0.0.1 (0 picks a free one)")
	uiCmd.Flags().StringVar(&uiFlags.collections, "collections-dir", zenithDataPath("collections"), "Root directory of the collections")
	uiCmd.Flags().BoolVar(&uiFlags.noOpen, "no-open", false, "Do not open a browser")
}

// runUI serves the dashboard until ctx is done.
func runUI(ctx context.Context, o uiOptions) error {
	emb, _, release, err := httpEmbedder(cliFlags.embedder, cliFlags.model)
	if err != nil {
		return err
	}
	defer release()
	if err := preflightEmbedder(ctx); err != nil {
		return err
	}
	lis, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", o.port))
	if err != nil {
		return fmt.Errorf("%w (choose another with --port)", err)
	}
	defer lis.Close()
	_, port, err := net.SplitHostPort(lis.Addr().String())
	if err != nil {
		return err
	}
	// Shared: zenith-mcp may have the same collections in use.
	mgr, err := collections.New(collections.Config{
		Root:                        o.collections,
		Embedder:                    emb,
		Shared:                      true,
		QueryCacheSize:              cliFlags.queryCacheSize,
		QueryCacheTTL:               cliFlags.queryCacheTTL,
		QueryCacheSemanticThreshold: cliFlags.queryCacheSemanticThreshold,
		ANNThresholdBandPct:         cliFlags.annThresholdBandPct,
	})
	if err != nil {
		return fmt.Errorf("collections: %w", err)
	}

	dashboard := webui.New(webui.Config{Manager: mgr, Keyword: emb == nil || cliFlags.embedder == "deterministic"})
	// No write timeout: indexing a large folder answers when it is done.
	hs := &http.Server{
		Handler:           dashboard.Handler(port),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go mgr.Run(ctx, time.Minute)
	served := make(chan error, 1)
	go func() {
		defer panics.Recover("ui: server", func(err error) { served <- err })
		served <- hs.Serve(lis)
	}()

	// Printed, never logged: the link is the way in.
	fmt.Fprintf(o.out, "ZENITH dashboard: %s\nPress Ctrl-C to stop.\n", dashboard.Link(port))
	if !o.noOpen {
		if err := o.open(dashboard.LaunchLink(port)); err != nil {
			slog.Warn("could not open a browser; open the address yourself", "error", err)
		}
	}

	select {
	case err = <-served:
	case <-ctx.Done():
		shut, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if hs.Shutdown(shut) != nil {
			_ = hs.Close()
		}
		err = <-served
	}
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, mgr.CloseAll())
}

// browserCommand is the program that opens url on goos.
func browserCommand(goos, url string) (string, []string) {
	switch goos {
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", url}
	case "darwin":
		return "open", []string{url}
	}
	return "xdg-open", []string{url}
}

func openBrowser(url string) error {
	name, args := browserCommand(runtime.GOOS, url)
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		defer panics.Recover("ui: browser", nil)
		_ = cmd.Wait()
	}()
	return nil
}
