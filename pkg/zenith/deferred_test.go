package zenith

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Folders can be made searchable first and given sentence vectors by a second
// AddDir, and the result must rank as one AddDir does.
func TestAddDirSentenceVectorsLater(t *testing.T) {
	dir := t.TempDir()
	for i := range 6 {
		body := fmt.Sprintf("The ledger keeps note %d about payments settled on Friday. ", i) +
			groupedText(fmt.Sprintf("topic%d", i), 3)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	open := func() *DB {
		db, err := Open(":memory:", WithEmbedder(&groupEmbedder{}), WithoutWordVectors())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	ctx := context.Background()
	file := filepath.Join(dir, "f0.txt")

	once, twice := open(), open()
	if _, err := once.AddDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	rep, err := twice.AddDir(ContextWithoutSentenceVectors(ctx), dir)
	if err != nil || rep.Added != 6 {
		t.Fatalf("first pass: %+v, %v", rep, err)
	}
	if !twice.LacksSentenceVectors(file) {
		t.Fatal("the first pass made sentence vectors")
	}
	if got, err := twice.Search(ctx, "payments settled"); err != nil || len(got) == 0 {
		t.Fatalf("not searchable after the first pass: %v, %v", got, err)
	}
	if rep, err = twice.AddDir(ContextWithoutSentenceVectors(ctx), dir); err != nil || rep.Unchanged != 6 {
		t.Fatalf("a repeated first pass: %+v, %v", rep, err)
	}
	if rep, err = twice.AddDir(ctx, dir); err != nil || rep.Updated != 6 {
		t.Fatalf("second pass: %+v, %v", rep, err)
	}
	if twice.LacksSentenceVectors(file) {
		t.Fatal("the second pass made no sentence vectors")
	}
	if rep, err = twice.AddDir(ctx, dir); err != nil || rep.Unchanged != 6 {
		t.Fatalf("a third pass: %+v, %v", rep, err)
	}

	for _, q := range []string{"payments settled on Friday", "topic2 opens group b"} {
		a, err := once.Retrieve(ctx, q, RetrieveOptions{})
		if err != nil {
			t.Fatal(err)
		}
		b, err := twice.Retrieve(ctx, q, RetrieveOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if x, y := fmt.Sprintf("%+v", a), fmt.Sprintf("%+v", b); x != y {
			t.Errorf("%q: one pass\n%s\ntwo passes\n%s", q, x, y)
		}
	}
}
