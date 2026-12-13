package zenith_test

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func corrOpen(t *testing.T) *zenith.DB {
	t.Helper()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func corrIDs(rs []zenith.Result) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.ID
	}
	return out
}

func firstIs(t *testing.T, db *zenith.DB, query, want string) {
	t.Helper()
	rs, err := db.Search(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) == 0 || rs[0].ID != want {
		t.Errorf("search %q = %v, want %q first", query, corrIDs(rs), want)
	}
}

// What a user expects from "hybrid search", checked end to end.
func TestSearchBehaviour_ExactTypoPhoneticAndPrefix(t *testing.T) {
	db := corrOpen(t)
	ctx := context.Background()
	db.AddBatch(ctx, map[string]string{
		"k8s":     "Kubernetes orchestrates containers across a cluster of machines",
		"pg":      "PostgreSQL is a relational database with strong transaction guarantees",
		"gardens": "Tomatoes and basil grow well in a sunny vegetable garden",
		"smith":   "Contact Smith in accounting about the quarterly invoice",
		"auth":    "Authentication tokens expire after fifteen minutes",
	})
	firstIs(t, db, "kubernetes cluster", "k8s")
	firstIs(t, db, "kubernetse", "k8s")         // transposition typo
	firstIs(t, db, "postgre database", "pg")    // partial word
	firstIs(t, db, "vegtable garden", "gardens") // dropped letter
	firstIs(t, db, "Smyth", "smith")            // sounds alike
	firstIs(t, db, "authenticaton", "auth")     // missing letter
}

func TestSearchBehaviour_DeleteAndReplaceTakeEffectImmediately(t *testing.T) {
	db := corrOpen(t)
	ctx := context.Background()
	db.Add(ctx, "a", "unique zebra stripes")
	db.Add(ctx, "b", "common horse hooves")
	if err := db.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if rs, _ := db.Search(ctx, "zebra"); len(rs) != 0 {
		t.Errorf("deleted document still found: %v", corrIDs(rs))
	}
	db.Add(ctx, "b", "now about giraffes only")
	if rs, _ := db.Search(ctx, "horse"); len(rs) != 0 {
		t.Errorf("replaced text still searchable: %v", corrIDs(rs))
	}
	firstIs(t, db, "giraffes", "b")
	if n := db.Count(); n != 1 {
		t.Errorf("count = %d, want 1", n)
	}
}

func TestSearchBehaviour_FilterNeverLeaksAndLimitHolds(t *testing.T) {
	db := corrOpen(t)
	ctx := context.Background()
	for i := 0; i < 40; i++ {
		db.AddWithAttrs(ctx, fmt.Sprintf("d%02d", i), "shared searchable phrase", zenith.Attrs{"group": fmt.Sprint(i % 4), "n": i})
	}
	rs, _ := db.Search(ctx, "searchable", zenith.WithFilter(zenith.Eq("group", "2")), zenith.Limit(100))
	if len(rs) != 10 {
		t.Fatalf("group 2 has 10 docs, search returned %d", len(rs))
	}
	for _, r := range rs {
		if r.Attrs["group"] != "2" {
			t.Errorf("%s leaked through the filter: %v", r.ID, r.Attrs)
		}
	}
	rs, _ = db.Search(ctx, "searchable", zenith.Limit(7))
	if len(rs) != 7 {
		t.Errorf("limit 7 returned %d", len(rs))
	}
	rs, _ = db.Search(ctx, "searchable", zenith.WithFilter(zenith.Range("n", 10, 12)), zenith.Limit(100))
	if len(rs) != 3 {
		t.Errorf("range 10..12 returned %d, want 3", len(rs))
	}
}

func TestSearchBehaviour_ScoresAreSaneAndOrderIsStable(t *testing.T) {
	db := corrOpen(t)
	ctx := context.Background()
	for i := 0; i < 30; i++ {
		db.Add(ctx, fmt.Sprintf("d%02d", i), fmt.Sprintf("document %d about topic%d and shared words", i, i%3))
	}
	first, _ := db.Search(ctx, "topic1 shared", zenith.Limit(20))
	for i, r := range first {
		if math.IsNaN(r.Score) || math.IsInf(r.Score, 0) || r.Score < 0 || r.Score > 1 {
			t.Errorf("%s score %v out of [0,1]", r.ID, r.Score)
		}
		if i > 0 && first[i-1].Score < r.Score {
			t.Errorf("results not in descending score order at %d", i)
		}
	}
	for n := 0; n < 5; n++ {
		again, _ := db.Search(ctx, "topic1 shared", zenith.Limit(20))
		if fmt.Sprint(corrIDs(again)) != fmt.Sprint(corrIDs(first)) {
			t.Fatalf("ordering changed between identical searches:\n%v\n%v", corrIDs(first), corrIDs(again))
		}
	}
}

func TestSearchBehaviour_ReopenGivesIdenticalResults(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "r.zdb")
	db, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		db.AddWithAttrs(ctx, fmt.Sprintf("d%02d", i), fmt.Sprintf("record %d regarding subject%d", i, i%5), zenith.Attrs{"k": i % 5})
	}
	db.Delete(ctx, "d07")
	before, _ := db.Search(ctx, "subject3 record", zenith.Limit(30))
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	after, _ := db.Search(ctx, "subject3 record", zenith.Limit(30))
	if fmt.Sprint(corrIDs(before)) != fmt.Sprint(corrIDs(after)) {
		t.Fatalf("results changed across a restart:\n%v\n%v", corrIDs(before), corrIDs(after))
	}
	if db.Count() != 49 {
		t.Errorf("count after reopen = %d, want 49", db.Count())
	}
}

// With a vector the engine can rank by meaning alone: this embedder places
// documents on a plane, and the query shares no word with any document, so
// only the vector list can order them. Expected order is cosine similarity,
// worked out by hand.
func TestSearchBehaviour_VectorListOrdersByCosineSimilarity(t *testing.T) {
	emb := &fixedVecEmbedder{dims: 2, vecs: map[string][]float32{
		"alpha doc":   {1, 0},        // cos with (1, .2) ~ 0.98
		"beta doc":    {0.7, 0.7},    // ~ 0.84
		"gamma doc":   {0, 1},        // ~ 0.19
		"delta doc":   {-1, 0},       // ~ -0.98
		"zzzz qqqq":   {1, 0.2},      // the query text
	}}
	db, err := zenith.Open(":memory:", zenith.WithEmbedder(emb))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, id := range []string{"alpha", "beta", "gamma", "delta"} {
		if err := db.Add(ctx, id, id+" doc"); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := db.Search(ctx, "zzzz qqqq", zenith.Limit(4))
	if err != nil {
		t.Fatal(err)
	}
	got := corrIDs(rs)
	if len(got) < 3 || got[0] != "alpha" || got[1] != "beta" || got[2] != "gamma" {
		t.Fatalf("order = %v, want alpha, beta, gamma first by cosine", got)
	}
}

// With the real bundled model: the query shares no word with the answer, so a
// keyword-only engine cannot find it. Skipped when the build has no model.
func TestSearchBehaviour_RealModelFindsMeaningWithoutSharedWords(t *testing.T) {
	db, err := zenith.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.Semantic() {
		t.Skip("this build has no embedding model (CGo off)")
	}
	ctx := context.Background()
	db.AddBatch(ctx, map[string]string{
		"car":    "The automobile engine needs fresh oil every few thousand miles",
		"cook":   "Simmer the tomato sauce slowly with garlic and basil",
		"finace": "The central bank raised interest rates to curb inflation",
	})
	firstIs(t, db, "how do I maintain my vehicle motor", "car")
	firstIs(t, db, "monetary policy and rising prices", "finace")
	firstIs(t, db, "preparing an italian dinner", "cook")
}
