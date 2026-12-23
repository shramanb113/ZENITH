package zenith

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A document that should have sentence vectors and has none is stale, so that
// indexing it again gives it them; unless the database is opened without them.
func TestStaleLayout_MissingSentenceVectors(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "s.db")
	db, _ := openGroupDB(t, path, WithoutSentenceVectors())
	long := groupedText("epsilon", 3)
	if err := db.AddBatch(ctx, map[string]string{"long": long, "short": "one short text."}); err != nil {
		t.Fatal(err)
	}
	if stale, checked := db.StaleLayout(100); stale != 0 || checked != 2 {
		t.Errorf("opened without sentence vectors: %d of %d stale, want 0 of 2", stale, checked)
	}
	if db.LacksSentenceVectors("long") {
		t.Error("LacksSentenceVectors with the option off")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, _ = openGroupDB(t, path)
	if stale, checked := db.StaleLayout(100); stale != 1 || checked != 2 {
		t.Errorf("%d of %d stale, want 1 of 2", stale, checked)
	}
	if !db.LacksSentenceVectors("long") || db.LacksSentenceVectors("short") || db.LacksSentenceVectors("absent") {
		t.Error("LacksSentenceVectors: want true for long only")
	}
	if err := db.Add(ctx, "long", long); err != nil {
		t.Fatal(err)
	}
	if stale, _ := db.StaleLayout(100); stale != 0 || db.LacksSentenceVectors("long") {
		t.Errorf("after adding again: %d stale", stale)
	}
}

// A document stored in parts, and a file, are stale when any passage lacks them.
func TestStaleLayout_MissingSentenceVectorsInPartsAndFiles(t *testing.T) {
	ctx := context.Background()
	emb := &windowedGroupEmbedder{}
	db, err := Open(":memory:", WithEmbedder(emb), WithoutWordVectors())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	emb.failOn = "closes group"

	text := groupedText("zeta", 12) // several parts
	if err := db.Add(ctx, "doc", text); err != nil {
		t.Fatal(err)
	}
	if db.Passages("doc") < 2 {
		t.Fatal("the test document was stored whole")
	}
	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte(groupedText("eta", 2)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddFile(ctx, file, FileID("file")); err != nil {
		t.Fatal(err)
	}
	if stale, checked := db.StaleLayout(100); stale != 2 || checked != 2 {
		t.Errorf("%d of %d stale, want 2 of 2", stale, checked)
	}
	for _, id := range []string{"doc", "file"} {
		if !db.LacksSentenceVectors(id) {
			t.Errorf("LacksSentenceVectors(%q) = false", id)
		}
	}
}

func TestSentenceVectors_PartialFailureWarnsOnce(t *testing.T) {
	ctx := context.Background()
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)

	db, emb := openGroupDB(t, ":memory:")
	emb.failOn = "closes group"
	docs := map[string]string{"short": "one short text."}
	for _, id := range []string{"a", "b", "c"} {
		docs[id] = groupedText(id, 40) // several batches
	}
	if err := db.AddBatch(ctx, docs); err != nil {
		t.Fatal(err)
	}
	out := log.String()
	if n := strings.Count(out, "level=WARN"); n != 1 || !strings.Contains(out, "3 of 4 documents") {
		t.Errorf("want one warning naming 3 of 4 documents, got %d:\n%s", n, out)
	}
}

type windowedGroupEmbedder struct{ groupEmbedder }

func (*windowedGroupEmbedder) CountTokens(s string) int { return len(strings.Fields(s)) }
func (*windowedGroupEmbedder) TokenBudget() int         { return 100 }
