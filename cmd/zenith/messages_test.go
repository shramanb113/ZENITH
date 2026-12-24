package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPruneDryRunDoesNotSayRemoved(t *testing.T) {
	if got := pruneSummary(2, 1, true); !strings.Contains(got, "would remove 2 documents of 1 vanished file") {
		t.Errorf("dry run: %q", got)
	}
	if got := pruneSummary(1, 2, false); !strings.Contains(got, "removed 1 document of 2 vanished files") || strings.Contains(got, "would") {
		t.Errorf("real run: %q", got)
	}
}

func TestServeKeyIsNotAFlagDefault(t *testing.T) {
	if f := serveCmd.Flags().Lookup("key"); f.DefValue != "" {
		t.Errorf("--key default = %q: help would print the secret", f.DefValue)
	}
	t.Setenv("ZENITH_KEY", "from-env")
	if serveKey("") != "from-env" || serveKey("flag") != "flag" {
		t.Error("the flag wins, else ZENITH_KEY")
	}
}

func TestSearchingAMissingIndexIsAnError(t *testing.T) {
	old := cliFlags.dbPath
	defer func() { cliFlags.dbPath = old }()
	cliFlags.dbPath = filepath.Join(t.TempDir(), "nope.db")
	err := searchCmd.RunE(searchCmd, []string{"hello"})
	if err == nil || !strings.Contains(err.Error(), "no index at") || !strings.Contains(err.Error(), "zenith index") {
		t.Fatalf("got %v", err)
	}
}

func TestSearchArguments(t *testing.T) {
	if err := searchCmd.Args(searchCmd, []string{""}); err == nil {
		t.Error("an empty query must be refused")
	}
	old := searchFlags.maxResults
	defer func() { searchFlags.maxResults = old }()
	searchFlags.maxResults = -1
	if err := searchCmd.RunE(searchCmd, []string{"x"}); err == nil || !strings.Contains(err.Error(), "--max") {
		t.Errorf("--max -1: %v", err)
	}
}
