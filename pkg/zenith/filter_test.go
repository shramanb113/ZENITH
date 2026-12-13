package zenith_test

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/storage/wal"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func idsOf(rs []zenith.Result) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.ID
	}
	sort.Strings(out)
	return out
}

func sameIDs(t *testing.T, got []zenith.Result, want ...string) {
	t.Helper()
	sort.Strings(want)
	g := idsOf(got)
	if len(g) != len(want) {
		t.Fatalf("ids = %v, want %v", g, want)
	}
	for i := range g {
		if g[i] != want[i] {
			t.Fatalf("ids = %v, want %v", g, want)
		}
	}
}

func seedFilterDocs(t *testing.T, db *zenith.DB) {
	t.Helper()
	docs := []struct {
		id, text string
		attrs    zenith.Attrs
	}{
		{"en2020", "kubernetes cluster networking guide", zenith.Attrs{"lang": "en", "year": 2020, "public": true}},
		{"en2024", "kubernetes cluster networking guide", zenith.Attrs{"lang": "en", "year": 2024, "public": false}},
		{"fr2022", "kubernetes cluster networking guide", zenith.Attrs{"lang": "fr", "year": 2022, "public": true}},
		{"noattrs", "kubernetes cluster networking guide", nil},
	}
	for _, d := range docs {
		if err := db.AddWithAttrs(bgCtx(), d.id, d.text, d.attrs); err != nil {
			t.Fatalf("AddWithAttrs(%s): %v", d.id, err)
		}
	}
}

func TestFilter_EqInRangeAndCombinators(t *testing.T) {
	db := openMem(t)
	seedFilterDocs(t, db)

	cases := []struct {
		name string
		f    zenith.Filter
		want []string
	}{
		{"eq string", zenith.Eq("lang", "en"), []string{"en2020", "en2024"}},
		{"eq number", zenith.Eq("year", 2022), []string{"fr2022"}},
		{"eq bool", zenith.Eq("public", true), []string{"en2020", "fr2022"}},
		{"eq type mismatch", zenith.Eq("year", "2022"), nil},
		{"in", zenith.In("lang", "fr", "de"), []string{"fr2022"}},
		{"range inclusive", zenith.Range("year", 2020, 2022), []string{"en2020", "fr2022"}},
		{"range open end", zenith.Range("year", 2023, math.Inf(1)), []string{"en2024"}},
		{"exists", zenith.Exists("lang"), []string{"en2020", "en2024", "fr2022"}},
		{"and", zenith.And(zenith.Eq("lang", "en"), zenith.Eq("public", true)), []string{"en2020"}},
		{"or", zenith.Or(zenith.Eq("lang", "fr"), zenith.Range("year", 2024, 2024)), []string{"en2024", "fr2022"}},
		{"not includes attr-less", zenith.Not(zenith.Eq("lang", "en")), []string{"fr2022", "noattrs"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs, err := db.Search(bgCtx(), "kubernetes networking", zenith.WithFilter(tc.f))
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			sameIDs(t, rs, tc.want...)
		})
	}
}

func TestFilter_NoFilterReturnsEverything(t *testing.T) {
	db := openMem(t)
	seedFilterDocs(t, db)
	rs, err := db.Search(bgCtx(), "kubernetes networking")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	sameIDs(t, rs, "en2020", "en2024", "fr2022", "noattrs")
}

// The filter must shape the candidate set before ranking, so Limit(1) returns
// the best *matching* document even when the global best is filtered out.
func TestFilter_AppliesBeforeLimit(t *testing.T) {
	db := openMem(t)
	if err := db.AddWithAttrs(bgCtx(), "best", "zebra zebra zebra zebra", zenith.Attrs{"tier": "gold"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(bgCtx(), "worse", "zebra crossing", zenith.Attrs{"tier": "silver"}); err != nil {
		t.Fatal(err)
	}
	rs, err := db.Search(bgCtx(), "zebra", zenith.WithFilter(zenith.Eq("tier", "silver")), zenith.Limit(1))
	if err != nil {
		t.Fatal(err)
	}
	sameIDs(t, rs, "worse")
}

// In hybrid mode the vector pass returns every document; the filter must
// prune that set too, not just the lexical one.
func TestFilter_HybridVectorPassIsFiltered(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithEmbedder(&customEmbedder{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.AddWithAttrs(bgCtx(), "en", "alpha bravo", zenith.Attrs{"lang": "en"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(bgCtx(), "fr", "charlie delta", zenith.Attrs{"lang": "fr"}); err != nil {
		t.Fatal(err)
	}
	rs, err := db.Search(bgCtx(), "alpha", zenith.WithFilter(zenith.Eq("lang", "fr")))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.ID == "en" {
			t.Fatalf("filtered-out document %q leaked through the vector pass", r.ID)
		}
	}
}

func TestFilter_ReAddReplacesAttrs(t *testing.T) {
	db := openMem(t)
	if err := db.AddWithAttrs(bgCtx(), "d", "some text here", zenith.Attrs{"k": "v1"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(bgCtx(), "d", "some text here", zenith.Attrs{"k": "v2"}); err != nil {
		t.Fatal(err)
	}
	rs, _ := db.Search(bgCtx(), "text", zenith.WithFilter(zenith.Eq("k", "v1")))
	sameIDs(t, rs)
	rs, _ = db.Search(bgCtx(), "text", zenith.WithFilter(zenith.Eq("k", "v2")))
	sameIDs(t, rs, "d")

	mustAdd(t, db, "d", "some text here")
	rs, _ = db.Search(bgCtx(), "text", zenith.WithFilter(zenith.Exists("k")))
	sameIDs(t, rs)
}

func TestFilter_DeleteRemovesDoc(t *testing.T) {
	db := openMem(t)
	seedFilterDocs(t, db)
	if err := db.Delete(bgCtx(), "en2020"); err != nil {
		t.Fatal(err)
	}
	rs, _ := db.Search(bgCtx(), "kubernetes", zenith.WithFilter(zenith.Eq("lang", "en")))
	sameIDs(t, rs, "en2024")
}

func TestFilter_AddBatchWithAttrs(t *testing.T) {
	db := openMem(t)
	err := db.AddBatchWithAttrs(bgCtx(),
		map[string]string{"a": "shared words here", "b": "shared words here", "c": "shared words here"},
		map[string]zenith.Attrs{"a": {"grp": "x"}, "b": {"grp": "y"}})
	if err != nil {
		t.Fatal(err)
	}
	rs, _ := db.Search(bgCtx(), "shared", zenith.WithFilter(zenith.Eq("grp", "x")))
	sameIDs(t, rs, "a")
	rs, _ = db.Search(bgCtx(), "shared", zenith.WithFilter(zenith.Not(zenith.Exists("grp"))))
	sameIDs(t, rs, "c")
}

func TestGetAttrs_RoundTripsStoredMetadata(t *testing.T) {
	db := openMem(t)
	if err := db.AddWithAttrs(bgCtx(), "a", "some text", zenith.Attrs{"tenant": "acme", "year": 2024, "ok": true}); err != nil {
		t.Fatal(err)
	}
	attrs, err := db.GetAttrs("a")
	if err != nil {
		t.Fatalf("GetAttrs: %v", err)
	}
	if attrs["tenant"] != "acme" || attrs["year"] != 2024.0 || attrs["ok"] != true {
		t.Fatalf("GetAttrs: got %+v", attrs)
	}
}

func TestGetAttrs_NoAttrsReturnsNil(t *testing.T) {
	db := openMem(t)
	if err := db.Add(bgCtx(), "a", "some text"); err != nil {
		t.Fatal(err)
	}
	attrs, err := db.GetAttrs("a")
	if err != nil || attrs != nil {
		t.Fatalf("GetAttrs on doc without attrs: got %+v, %v", attrs, err)
	}
}

func TestGetAttrs_UnknownDocReturnsNilNoError(t *testing.T) {
	db := openMem(t)
	attrs, err := db.GetAttrs("ghost")
	if err != nil || attrs != nil {
		t.Fatalf("GetAttrs on unknown doc: got %+v, %v", attrs, err)
	}
}

func TestFilter_InvalidAttrs(t *testing.T) {
	db := openMem(t)
	for name, a := range map[string]zenith.Attrs{
		"empty key":    {"": "x"},
		"nested slice": {"k": [][]string{{"a"}}},
		"nil value":    {"k": nil},
		"nan":          {"k": math.NaN()},
	} {
		if err := db.AddWithAttrs(bgCtx(), "d", "text", a); !errors.Is(err, zenith.ErrInvalidAttrs) {
			t.Errorf("%s: err = %v, want ErrInvalidAttrs", name, err)
		}
	}
}

// A flat slice is a valid array attribute (not rejected like the nested case
// above) — Eq/In/Range match it under "any element matches" semantics.
func TestFilter_ArrayAttrs(t *testing.T) {
	db := openMem(t)
	seed := []struct {
		id, text string
		attrs    zenith.Attrs
	}{
		{"a", "kubernetes cluster networking guide", zenith.Attrs{"tags": []string{"go", "infra"}}},
		{"b", "kubernetes cluster networking guide", zenith.Attrs{"tags": []string{"python", "infra"}}},
		{"c", "kubernetes cluster networking guide", zenith.Attrs{"tags": []string{"rust"}}},
		{"d", "kubernetes cluster networking guide", zenith.Attrs{"scores": []int{10, 20, 30}}},
	}
	for _, s := range seed {
		if err := db.AddWithAttrs(bgCtx(), s.id, s.text, s.attrs); err != nil {
			t.Fatalf("AddWithAttrs(%s): %v", s.id, err)
		}
	}

	cases := []struct {
		name string
		f    zenith.Filter
		want []string
	}{
		{"eq matches any element", zenith.Eq("tags", "infra"), []string{"a", "b"}},
		{"eq matches sole element", zenith.Eq("tags", "rust"), []string{"c"}},
		{"eq no match", zenith.Eq("tags", "java"), nil},
		{"in across array elements", zenith.In("tags", "go", "rust"), []string{"a", "c"}},
		{"range over numeric array", zenith.Range("scores", 15, 25), []string{"d"}},
		{"range out of array bounds", zenith.Range("scores", 100, 200), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs, err := db.Search(bgCtx(), "kubernetes networking", zenith.WithFilter(tc.f), zenith.Limit(100))
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			sameIDs(t, rs, tc.want...)
		})
	}
}

func TestFilter_PrefixAndContains(t *testing.T) {
	db := openMem(t)
	seed := []struct {
		id, text string
		attrs    zenith.Attrs
	}{
		{"a", "kubernetes cluster networking guide", zenith.Attrs{"path": "/docs/guide/intro"}},
		{"b", "kubernetes cluster networking guide", zenith.Attrs{"path": "/docs/api/reference"}},
		{"c", "kubernetes cluster networking guide", zenith.Attrs{"path": "/blog/release-notes"}},
		{"d", "kubernetes cluster networking guide", zenith.Attrs{"path": 42}},
	}
	for _, s := range seed {
		if err := db.AddWithAttrs(bgCtx(), s.id, s.text, s.attrs); err != nil {
			t.Fatalf("AddWithAttrs(%s): %v", s.id, err)
		}
	}

	cases := []struct {
		name string
		f    zenith.Filter
		want []string
	}{
		{"prefix matches", zenith.Prefix("path", "/docs/"), []string{"a", "b"}},
		{"prefix no match", zenith.Prefix("path", "/nope/"), nil},
		{"prefix on non-string never matches", zenith.Prefix("path", "4"), nil},
		{"contains matches", zenith.Contains("path", "release"), []string{"c"}},
		{"contains no match", zenith.Contains("path", "nope"), nil},
		{"contains on non-string never matches", zenith.Contains("path", "42"), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs, err := db.Search(bgCtx(), "kubernetes networking", zenith.WithFilter(tc.f), zenith.Limit(100))
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			sameIDs(t, rs, tc.want...)
		})
	}
}

// Explain used to reject WithFilter; now the two combine: only documents that
// satisfy the filter are explained, with their signals.
func TestFilter_CombinesWithExplain(t *testing.T) {
	db := openMem(t)
	seedFilterDocs(t, db)
	res, err := db.Search(bgCtx(), "kubernetes networking", zenith.Explain(), zenith.Limit(100),
		zenith.WithFilter(zenith.And(zenith.Eq("lang", "en"), zenith.Eq("public", true))))
	if err != nil {
		t.Fatal(err)
	}
	sameIDs(t, res, "en2020")
	if res[0].Signals == nil || len(res[0].Signals.Terms) == 0 {
		t.Fatalf("explained result has no signals: %+v", res[0])
	}
	// Without a filter, every document is explained.
	all, err := db.Search(bgCtx(), "kubernetes networking", zenith.Explain(), zenith.Limit(100))
	if err != nil {
		t.Fatal(err)
	}
	sameIDs(t, all, "en2020", "en2024", "fr2022", "noattrs")
	// Not() matches the document that has no attributes at all.
	res, err = db.Search(bgCtx(), "kubernetes networking", zenith.Explain(), zenith.Limit(100),
		zenith.WithFilter(zenith.Not(zenith.Exists("lang"))))
	if err != nil {
		t.Fatal(err)
	}
	sameIDs(t, res, "noattrs")
}

func TestFilter_SurvivesCleanReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "attrs.db")
	db1, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	seedFilterDocs(t, db1)
	if err := db1.Close(); err != nil {
		t.Fatal(err)
	}
	db2, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	rs, _ := db2.Search(bgCtx(), "kubernetes", zenith.WithFilter(zenith.Range("year", 2021, 2025)))
	sameIDs(t, rs, "en2024", "fr2022")
}

// Attributes written to the WAL by AddWithAttrs must be replayed after a
// crash (no checkpoint): simulate by writing the WAL via a live DB, then
// copying it aside so Close's checkpoint cannot mask the replay path.
func TestFilter_SurvivesWALReplay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "walattrs.db")

	base, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}

	live, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if err := live.AddWithAttrs(bgCtx(), "wal1", "crash recovered attribute doc", zenith.Attrs{"src": "wal"}); err != nil {
		t.Fatal(err)
	}
	walBytes := readFileBytes(t, path+".wal")
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	// Restore the pre-checkpoint WAL and an empty baseline gob.
	writeFileBytes(t, path+".wal", walBytes)
	removeFile(t, path)
	w, recs, err := wal.OpenWAL(path+".wal", wal.WALConfig{SyncMode: wal.SyncAlways})
	if err != nil || len(recs) != 1 {
		t.Fatalf("WAL fixture: recs=%d err=%v", len(recs), err)
	}
	_ = w.Close()

	db, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db.Close()
	rs, _ := db.Search(bgCtx(), "recovered", zenith.WithFilter(zenith.Eq("src", "wal")))
	sameIDs(t, rs, "wal1")
}

func readFileBytes(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeFileBytes(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func removeFile(t *testing.T, p string) {
	t.Helper()
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}
