package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

func TestCompactAndMigrateTakeThePathArgument(t *testing.T) {
	db := "given.db"
	cmd := &cobra.Command{Use: "compact"}
	cmd.Flags().String("db", "default.db", "")
	got := "default.db"
	if err := dbArg(cmd, []string{db}, &got); err != nil || got != db {
		t.Fatalf("%q %v", got, err)
	}
	_ = cmd.Flags().Set("db", "other.db")
	if err := dbArg(cmd, []string{db}, &got); err == nil {
		t.Fatal("--db with an argument was accepted")
	}
}

func TestStrayArgumentsAreRefused(t *testing.T) {
	root := &cobra.Command{Use: "z"}
	sub := &cobra.Command{Use: "version", RunE: func(*cobra.Command, []string) error { return nil }}
	root.AddCommand(sub)
	refuseStrayArgs(root)
	root.SetArgs([]string{"version", "extra"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := root.Execute(); err == nil {
		t.Fatal("a stray argument was ignored")
	}
}

func TestCommandsDoNotReportOnAMissingIndex(t *testing.T) {
	old := cliFlags
	defer func() { cliFlags = old }()
	cliFlags.dbPath = filepath.Join(t.TempDir(), "none.db")
	cliFlags.storageDir = ""
	for name, c := range map[string]*cobra.Command{"status": statusCmd, "ls": lsCmd, "prune": pruneCmd, "rm": rmCmd, "suggest": suggestCmd} {
		if err := c.RunE(c, []string{"x"}); err == nil {
			t.Errorf("%s: no error for a missing index", name)
		}
	}
	if indexExists(cliFlags.dbPath) {
		t.Error("a read command created the index")
	}
}

func TestMetricsNeedTheKeyOffLoopback(t *testing.T) {
	h := requireKey("k", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	for header, want := range map[string]int{"": 401, "k": 200, "wrong": 401} {
		r := httptest.NewRequestWithContext(context.Background(), "GET", "/metrics", nil)
		r.Header.Set("X-Zenith-Key", header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("key %q: %d", header, w.Code)
		}
	}
}
