package zenith

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/index"
)

func TestAddFileReportsProgressAndCancels(t *testing.T) {
	db, err := Open(":memory:", WithEmbedder(&fixedEmbedder{"p"}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	file := filepath.Join(t.TempDir(), "big.md")
	var b strings.Builder
	for range 3000 {
		b.WriteString("# Heading\n\nA paragraph of several words about one thing.\n\n")
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	_, err = db.AddFile(ctx, file, FileOnProgress(func(int, int) { cancel() }))
	if !errors.Is(err, context.Canceled) || db.Count() != 0 {
		t.Fatalf("cancelled add: %v, %d documents", err, db.Count())
	}

	var calls [][2]int
	n, err := db.AddFile(context.Background(), file, FileOnProgress(func(d, total int) { calls = append(calls, [2]int{d, total}) }))
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) < 2 || calls[len(calls)-1] != [2]int{n, n} {
		t.Fatalf("progress %v for %d passages", calls, n)
	}
}

// Cancelled while the last file of a folder is embedded, AddDir says so rather
// than listing the file as one that failed.
func TestAddDir_CancelIsNotAFailedFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("alpha beta"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rep, err := db.AddDir(ContextWithProgress(ctx, func(int, int) { cancel() }), dir)
	if !errors.Is(err, context.Canceled) || len(rep.Failed) != 0 {
		t.Fatalf("err = %v, failed = %v", err, rep.Failed)
	}
}

func TestAddTransaction_NamesTheBadDocument(t *testing.T) {
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.AddTransaction(context.Background(), map[string]string{"good": "text", "blank": " "})
	if !errors.Is(err, ErrEmptyDocument) || !strings.Contains(err.Error(), `"blank"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestMismatchErrorSaysItOnce(t *testing.T) {
	err := mismatchError(fmt.Errorf("%w: file has %q, engine has %q", index.ErrEmbedderMismatch, "a", "b"), true, nil)
	if !errors.Is(err, ErrEmbedderMismatch) || strings.Count(err.Error(), "different embedder") != 1 || !strings.Contains(err.Error(), `file has "a"`) {
		t.Fatalf("err = %v", err)
	}
}
