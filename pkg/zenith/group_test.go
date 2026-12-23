package zenith

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

// groupedDB holds a long document, a file in several passages and short
// documents that share their words.
func groupedDB(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := longDoc(t)
	path := writeFile(t, filepath.Join(t.TempDir(), "a.md"), "# Title\n\n"+longText("needle", 100))
	if n, err := db.AddFile(ctx, path, FileID("a.md")); err != nil || n < 3 {
		t.Fatalf("passages = %d, %v", n, err)
	}
	if err := db.AddBatch(ctx, map[string]string{"small": "needle", "guide#draft": "needle draft", "guide#final": "needle final"}); err != nil {
		t.Fatal(err)
	}
	return db
}

func resultIDs(t *testing.T, db *DB, q string, opts ...SearchOption) []string {
	t.Helper()
	rs, err := db.Search(context.Background(), q, append(opts, Limit(1000))...)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	return ids
}

// filePassages counts the results that are passages of a.md.
func filePassages(ids []string) (n int) {
	for _, id := range ids {
		if len(id) > 5 && id[:5] == "a.md#" {
			n++
		}
	}
	return n
}

func TestSearch_GroupFilesOneResultPerFile(t *testing.T) {
	db := groupedDB(t)
	if n := filePassages(resultIDs(t, db, "needle0 needle1")); n < 2 {
		t.Fatalf("%d passages of the file without grouping, want several", n)
	}
	// Parts alone leaves file passages apart.
	if n := filePassages(resultIDs(t, db, "needle0 needle1", FuseByDocument(KeywordBest))); n < 2 {
		t.Errorf("%d passages of the file under FuseByDocument, want several", n)
	}
	for name, opts := range map[string][]SearchOption{
		"files":            {GroupFiles()},
		"files, sum":       {FuseByDocument(KeywordSum), GroupFiles()},
		"files, sum, last": {GroupFiles(), FuseByDocument(KeywordSum)},
		"files, explain":   {GroupFiles(), Explain()},
	} {
		ids := resultIDs(t, db, "needle0 needle1", opts...)
		if n := filePassages(ids); n != 1 {
			t.Errorf("%s: %d results for the file: %v", name, n, ids)
		}
	}
	rs, err := db.Search(context.Background(), "needle0 needle1", GroupFiles())
	if err != nil {
		t.Fatal(err)
	}
	if r := rs[0]; len(r.Chunks) != 1 || r.Chunks[0].Line == 0 || r.Attrs["_line"] == nil {
		t.Errorf("best passage not shown: %+v", r)
	}
}

// A caller's "#" ids without file attributes are documents of their own.
func TestGroupFuse_CallerHashIDsNotGrouped(t *testing.T) {
	db := groupedDB(t)
	ids := resultIDs(t, db, "needle", GroupFiles())
	for _, id := range []string{"guide#draft", "guide#final", "small", "doc"} {
		if !slices.Contains(ids, id) {
			t.Errorf("%s missing from %v", id, ids)
		}
	}
}

// Options that change the ranking must not share cached results.
func TestSearch_FuseByDocumentCache(t *testing.T) {
	db := groupedDB(t)
	plain := resultIDs(t, db, "needle0 needle1")
	grouped := resultIDs(t, db, "needle0 needle1", GroupFiles())
	if filePassages(plain) < 2 || filePassages(grouped) != 1 {
		t.Fatalf("plain %v, grouped %v", plain, grouped)
	}
	if again := resultIDs(t, db, "needle0 needle1"); !slices.Equal(again, plain) {
		t.Errorf("plain search after a grouped one: %v, want %v", again, plain)
	}
}

// Documents come in fused order, each with its passages up to MaxPerSource.
func TestRetrieve_FuseByDocument(t *testing.T) {
	ctx := context.Background()
	db := groupedDB(t)
	for _, max := range []int{1, 2, -1} {
		pc, err := db.Retrieve(ctx, "needle", RetrieveOptions{MaxTokens: 100000, Candidates: 1000,
			DuplicateThreshold: -1, MinRelevance: -1, Diversity: 1, MaxPerSource: max}, GroupFiles())
		if err != nil {
			t.Fatal(err)
		}
		var order []string
		n := map[string]int{}
		for _, c := range pc.Citations {
			if n[c.Source] == 0 {
				order = append(order, c.Source)
			} else if order[len(order)-1] != c.Source {
				t.Errorf("max %d: passages of %s are apart", max, c.Source)
			}
			n[c.Source]++
		}
		want := map[string]int{"doc": max, "a.md": max}
		for source, w := range want {
			if max < 0 && n[source] < 3 || max > 0 && n[source] != w {
				t.Errorf("max %d: %d passages of %s", max, n[source], source)
			}
		}
		// Retrieve's sources are Search's documents, in the same order.
		var docs []string
		for _, id := range resultIDs(t, db, "needle", GroupFiles()) {
			if filePassages([]string{id}) == 1 {
				id = "a.md"
			}
			docs = append(docs, id)
		}
		if fmt.Sprint(order) != fmt.Sprint(docs) {
			t.Errorf("max %d: sources %v, Search %v", max, order, docs)
		}
	}
}

func TestSearch_FuseByDocumentInvalid(t *testing.T) {
	db := openTokens(t, ":memory:")
	defer db.Close()
	if _, err := db.Search(context.Background(), "x", FuseByDocument(7)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("err = %v", err)
	}
}
