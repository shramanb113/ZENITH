package zenith

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
