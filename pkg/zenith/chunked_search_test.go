package zenith

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// longDoc opens a database holding one long document whose words all match
// "needle", so that several of its parts are candidates.
func longDoc(t *testing.T) *DB {
	t.Helper()
	db := openTokens(t, ":memory:")
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("needle alpha beta gamma delta epsilon zeta eta\n")
	}
	if err := db.AddWithAttrs(context.Background(), "doc", b.String(), Attrs{"team": "core", "year": 2026}); err != nil {
		t.Fatal(err)
	}
	if len(stored(db)) < 8 {
		t.Fatalf("want many parts, got %v", stored(db))
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSearch_ChunkedDocOneResult(t *testing.T) {
	ctx := context.Background()
	db := longDoc(t)
	cases := map[string][]SearchOption{
		"plain":         nil,
		"explain":       {Explain()},
		"sort":          {SortBy("_line", true)},
		"filter attr":   {WithFilter(Eq("team", "core"))},
		"filter line":   {WithFilter(Range("_line", 5, 12))},
		"min relevance": {MinRelevance(0.1)},
	}
	for name, opts := range cases {
		rs, err := db.Search(ctx, "needle", opts...)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(rs) != 1 || rs[0].ID != "doc" || rs[0].Score <= 0 {
			t.Fatalf("%s: %+v", name, rs)
		}
		r := rs[0]
		if r.Attrs["team"] != "core" || r.Attrs["_line"].(float64) <= 0 {
			t.Fatalf("%s: attrs %v", name, r.Attrs)
		}
		for _, c := range r.Chunks {
			if c.Line <= 0 || c.End <= c.Start {
				t.Fatalf("%s: chunk without position: %+v", name, c)
			}
		}
		if name == "explain" && (r.Signals == nil || r.Signals.Lexical <= 0) {
			t.Fatalf("explain: signals %+v", r.Signals)
		}
		if name != "explain" && len(r.Chunks) == 0 {
			t.Fatalf("%s: no chunks", name)
		}
	}
	rs, facets, err := db.SearchWithFacets(ctx, "needle", []string{"team", "year"}, 0)
	if err != nil || len(rs) != 1 {
		t.Fatalf("facets search: %+v, %v", rs, err)
	}
	want := Facets{"team": {{Value: "core", Count: 1}}, "year": {{Value: float64(2026), Count: 1}}}
	if !reflect.DeepEqual(facets, want) {
		t.Fatalf("facets = %+v", facets)
	}
}

func TestFacets_ChunkedDocCountedOnce(t *testing.T) {
	db := longDoc(t)
	if err := db.AddWithAttrs(context.Background(), "small", "tiny needle", Attrs{"team": "core"}); err != nil {
		t.Fatal(err)
	}
	f, err := db.Facets([]string{"team"}, 0)
	if err != nil || !reflect.DeepEqual(f, Facets{"team": {{Value: "core", Count: 2}}}) {
		t.Fatalf("Facets = %+v, %v", f, err)
	}
}

func TestRetrieve_ChunkedCitesParent(t *testing.T) {
	db := longDoc(t)
	pc, err := db.Retrieve(context.Background(), "needle", RetrieveOptions{DuplicateThreshold: -1})
	if err != nil || len(pc.Citations) == 0 {
		t.Fatalf("%+v, %v", pc, err)
	}
	for _, c := range pc.Citations {
		if c.Source != "doc" || !strings.HasPrefix(c.ID, "doc||c") {
			t.Fatalf("citation %+v", c)
		}
	}
}

func TestExplain_ChunkedGrouped(t *testing.T) {
	db := longDoc(t)
	if err := db.Add(context.Background(), "other", "needle once"); err != nil {
		t.Fatal(err)
	}
	rs, err := db.Search(context.Background(), "needle", Explain())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range rs {
		ids = append(ids, r.ID)
		if r.Score <= 0 || r.Signals == nil {
			t.Fatalf("%+v", r)
		}
	}
	if len(ids) != 2 || !(ids[0] == "doc" || ids[1] == "doc") {
		t.Fatalf("ids = %v", ids)
	}
}
