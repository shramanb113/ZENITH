package zenith_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A passage cut from a file cites the file as its source and its own id, and
// Search reports where in the file it was.
func TestFilePassagesKnowTheirFile(t *testing.T) {
	ctx := context.Background()
	db := openBM25(t, nil)
	path := filepath.Join(t.TempDir(), "auth.go")
	src := "package auth\n\n// ValidateSession rejects an expired qzsession token.\nfunc ValidateSession() {}\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddFile(ctx, path, zenith.FileID("auth.go")); err != nil {
		t.Fatal(err)
	}

	pc, err := db.Retrieve(ctx, "qzsession", zenith.RetrieveOptions{MinRelevance: -1})
	if err != nil || len(pc.Citations) == 0 {
		t.Fatalf("retrieve: %+v %v", pc, err)
	}
	if c := pc.Citations[0]; c.Source != "auth.go" || c.ID != "auth.go#c0" {
		t.Fatalf("citation = %q from %q, want auth.go#c0 from auth.go", c.ID, c.Source)
	}

	for _, opts := range [][]zenith.SearchOption{nil, {zenith.Explain()}} {
		rs, err := db.Search(ctx, "qzsession", opts...)
		if err != nil || len(rs) == 0 {
			t.Fatalf("search: %v %v", rs, err)
		}
		if r := rs[0]; r.ID != "auth.go#c0" || len(r.Chunks) != 1 || r.Chunks[0].Index != 0 || r.Chunks[0].Page != 0 {
			t.Fatalf("result = %q chunks %+v, want the passage with chunk index 0", r.ID, r.Chunks)
		}
	}
}

// An id the user chose may look like a chunk id; only ZENITH's own file
// attributes make it one.
func TestUserIDThatLooksLikeAChunkIsNotOne(t *testing.T) {
	ctx := context.Background()
	db := openBM25(t, map[string]string{"notes#c1": "qzplain " + strings.Repeat("words ", 3)})
	pc, err := db.Retrieve(ctx, "qzplain", zenith.RetrieveOptions{MinRelevance: -1})
	if err != nil || len(pc.Citations) != 1 {
		t.Fatalf("retrieve: %+v %v", pc, err)
	}
	if got := pc.Citations[0].Source; got != "notes#c1" {
		t.Fatalf("source = %q, want the id itself", got)
	}
	rs, err := db.Search(ctx, "qzplain")
	if err != nil || len(rs) != 1 || rs[0].Chunks != nil {
		t.Fatalf("search: %+v %v, want no chunk metadata", rs, err)
	}
}
