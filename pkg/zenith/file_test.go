package zenith_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func openFileDB(t *testing.T) *zenith.DB {
	t.Helper()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestAddFile_PDFBecomesPagedPassagesYouCanSearch(t *testing.T) {
	db := openFileDB(t)
	pdf, _ := filepath.Abs(filepath.Join("..", "..", "internal", "ingest", "pdf", "testdata", "multipage.pdf"))
	n, err := db.AddFile(context.Background(), pdf, zenith.FileID("manual"), zenith.FileAttrs(zenith.Attrs{"team": "docs"}))
	if err != nil || n < 2 {
		t.Fatalf("AddFile = %d, %v; want several passages", n, err)
	}
	ids := db.IDs("manual#")
	if len(ids) != n {
		t.Fatalf("%d passages stored under manual#, AddFile said %d", len(ids), n)
	}
	got, ok, _ := db.Get(ids[0])
	if !ok || strings.TrimSpace(got) == "" {
		t.Fatalf("passage %s has no text", ids[0])
	}
	// Every passage knows its page and where it came from, plus the caller's attributes.
	rs, err := db.Search(context.Background(), strings.Fields(got)[0], zenith.Limit(3))
	if err != nil || len(rs) == 0 {
		t.Fatalf("search: %v %v", rs, err)
	}
	a := rs[0].Attrs
	if a["team"] != "docs" || a["source"] != pdf || a["page"] == nil {
		t.Fatalf("attrs = %v, want team, source and page", a)
	}

	// Adding the same file again replaces it: no duplicates, no leftovers.
	n2, err := db.AddFile(context.Background(), pdf, zenith.FileID("manual"))
	if err != nil || n2 != n || len(db.IDs("manual#")) != n {
		t.Fatalf("re-add = %d, %v; stored %d; want %d", n2, err, len(db.IDs("manual#")), n)
	}
}

func TestAddFile_TextFileIsSplitIntoPassages(t *testing.T) {
	db := openFileDB(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.md")
	var words []string
	for i := 0; i < 700; i++ {
		words = append(words, "word"+string(rune('a'+i%26)))
	}
	os.WriteFile(path, []byte(strings.Join(words, " ")+" zeppelin"), 0o644)
	n, err := db.AddFile(context.Background(), path)
	if err != nil || n < 2 {
		t.Fatalf("AddFile = %d, %v; want a long file split into several passages", n, err)
	}
	rs, _ := db.Search(context.Background(), "zeppelin")
	if len(rs) == 0 || !strings.HasPrefix(rs[0].ID, path+"#") {
		t.Fatalf("search found %+v, want a passage of %s", rs, path)
	}
}

func TestAddFile_RefusesWhatCannotBeIndexed(t *testing.T) {
	db := openFileDB(t)
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.txt")
	os.WriteFile(empty, nil, 0o644)
	if _, err := db.AddFile(context.Background(), empty); err == nil {
		t.Fatal("an empty file must be refused with an error")
	}
	if _, err := db.AddFile(context.Background(), filepath.Join(dir, "missing.txt")); err == nil {
		t.Fatal("a missing file must be an error")
	}
	if _, err := db.AddFile(context.Background(), ""); !strings.Contains(errString(err), "path") {
		t.Fatalf("empty path: %v", err)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
