package zenith

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
)

// tokenEmbedder has a small model window, so a few dozen words are already a
// long document. It needs no model, so these tests run with and without CGo.
type tokenEmbedder struct {
	budget int
	mu     sync.Mutex
	inputs []string
}

func newTokenEmbedder() *tokenEmbedder { return &tokenEmbedder{budget: 32} }

func (e *tokenEmbedder) vec(text string) []float32 {
	e.mu.Lock()
	e.inputs = append(e.inputs, text)
	e.mu.Unlock()
	v := make([]float32, 16)
	for _, w := range strings.Fields(strings.ToLower(text)) {
		h := fnv.New32a()
		h.Write([]byte(w))
		v[h.Sum32()%16]++
	}
	return v
}

func (e *tokenEmbedder) Embed(_ context.Context, t string) ([]float32, error) {
	return e.vec(t), nil
}

func (e *tokenEmbedder) EmbedBatch(_ context.Context, ts []string) ([][]float32, error) {
	out := make([][]float32, len(ts))
	for i, t := range ts {
		out[i] = e.vec(t)
	}
	return out, nil
}
func (e *tokenEmbedder) Dimensions() int          { return 16 }
func (e *tokenEmbedder) CountTokens(s string) int { return len(strings.Fields(s)) }
func (e *tokenEmbedder) TokenBudget() int         { return e.budget }

// longText is n distinct words in lines of eight, so it never repeats itself.
func longText(tag string, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "%s%d", tag, i)
		if i%8 == 7 {
			b.WriteString("\n")
		} else {
			b.WriteString(" ")
		}
	}
	return b.String()
}

func openTokens(t *testing.T, path string, opts ...Option) *DB {
	t.Helper()
	db, err := Open(path, append([]Option{WithEmbedder(newTokenEmbedder())}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func mustGet(t *testing.T, db *DB, id string) string {
	t.Helper()
	text, ok, err := db.Get(id)
	if err != nil || !ok {
		t.Fatalf("Get(%q) = found %v, %v", id, ok, err)
	}
	return text
}

// stored is the raw ids the engine holds, parts and all.
func stored(db *DB) []string {
	db.mu.RLock()
	defer db.mu.RUnlock()
	ids := db.engine.IDsWithPrefix("")
	slices.Sort(ids)
	return ids
}

func TestAdd_LongDocStoredInParts(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	text := longText("w", 200)
	if err := db.Add(ctx, "doc", text); err != nil {
		t.Fatal(err)
	}
	raw := stored(db)
	if len(raw) < 6 || raw[0] != "doc||c0" {
		t.Fatalf("stored ids = %v", raw)
	}
	if got := db.IDs(""); !reflect.DeepEqual(got, []string{"doc"}) {
		t.Fatalf("IDs = %v", got)
	}
	if n := db.Count(); n != 1 {
		t.Fatalf("Count = %d", n)
	}
	if mustGet(t, db, "doc") != text {
		t.Fatal("Get did not return the original text")
	}
	if got := mustGet(t, db, "doc||c1"); !strings.Contains(text, got) {
		t.Fatalf("a part is not a slice of the document: %q", got)
	}
}

func TestAdd_ShortDocUnchanged(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	if err := db.Add(ctx, "doc", "a few words only"); err != nil {
		t.Fatal(err)
	}
	if got := stored(db); !reflect.DeepEqual(got, []string{"doc"}) {
		t.Fatalf("stored ids = %v", got)
	}
	if a, err := db.GetAttrs("doc"); err != nil || len(a) != 0 {
		t.Fatalf("attrs = %v, %v", a, err)
	}
}

func TestAdd_ReplaceLongShortLong(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	for i, text := range []string{longText("a", 100), "short now", longText("b", 150), longText("c", 100), "short"} {
		if err := db.Add(ctx, "doc", text); err != nil {
			t.Fatal(err)
		}
		if got := mustGet(t, db, "doc"); got != text {
			t.Fatalf("step %d: Get returned another version", i)
		}
		if db.Count() != 1 || !reflect.DeepEqual(db.IDs(""), []string{"doc"}) {
			t.Fatalf("step %d: count %d ids %v", i, db.Count(), db.IDs(""))
		}
		whole := len(strings.Fields(text)) <= 32
		for _, id := range stored(db) {
			if (id == "doc") != whole {
				t.Fatalf("step %d: stale id %q in %v", i, id, stored(db))
			}
		}
	}
}

func TestAdd_ShrinkRemovesTailParts(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	if err := db.Add(ctx, "doc", longText("a", 300)); err != nil {
		t.Fatal(err)
	}
	before := len(stored(db))
	if err := db.Add(ctx, "doc", longText("a", 100)); err != nil {
		t.Fatal(err)
	}
	if after := len(stored(db)); after >= before || mustGet(t, db, "doc") != longText("a", 100) {
		t.Fatalf("parts went %d -> %d", before, after)
	}
}

func TestAdd_IdempotentReAdd(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	text := longText("w", 120)
	add := func() ([]string, []Result) {
		if err := db.Add(ctx, "doc", text); err != nil {
			t.Fatal(err)
		}
		rs, err := db.Search(ctx, "w3 w70", WithoutRelevance())
		if err != nil {
			t.Fatal(err)
		}
		return stored(db), rs
	}
	ids1, rs1 := add()
	ids2, rs2 := add()
	if !reflect.DeepEqual(ids1, ids2) || mustGet(t, db, "doc") != text {
		t.Fatalf("ids %v -> %v", ids1, ids2)
	}
	if len(rs1) != len(rs2) || rs1[0].Score != rs2[0].Score {
		t.Fatalf("scores changed: %+v -> %+v", rs1, rs2)
	}
}

func TestAdd_HashInCallerID(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	text := longText("h", 100)
	if err := db.Add(ctx, "notes#c1", text); err != nil {
		t.Fatal(err)
	}
	if err := db.Add(ctx, "notes", "short sibling"); err != nil {
		t.Fatal(err)
	}
	if got := db.IDs(""); !reflect.DeepEqual(got, []string{"notes", "notes#c1"}) {
		t.Fatalf("IDs = %v", got)
	}
	if mustGet(t, db, "notes#c1") != text || mustGet(t, db, "notes") != "short sibling" {
		t.Fatal("documents mixed up")
	}
	if ref, ok := chunkid.Parse(chunkid.Part("notes#c1", 0)); !ok || ref.Doc != "notes#c1" {
		t.Fatalf("parse %+v", ref)
	}
}

func TestDelete_RemovesAllParts(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	for _, id := range []string{"a", "b", "c"} {
		if err := db.Add(ctx, id, longText(id, 100)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err := db.RemoveBatch(ctx, []string{"b", "missing"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range stored(db) {
		if !strings.HasPrefix(id, "c||") {
			t.Fatalf("left over %q", id)
		}
	}
	n, err := db.RemoveByPrefix(ctx, "c")
	if err != nil || n != 1 || len(stored(db)) != 0 || db.Count() != 0 {
		t.Fatalf("RemoveByPrefix = %d, %v; left %v, count %d", n, err, stored(db), db.Count())
	}
}

func TestDelete_PartIDRefused(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	text := longText("w", 100)
	if err := db.Add(ctx, "doc", text); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(ctx, "doc||c0"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("Delete(part) = %v", err)
	}
	if err := db.RemoveBatch(ctx, []string{"doc||c1"}); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("RemoveBatch(part) = %v", err)
	}
	if mustGet(t, db, "doc") != text {
		t.Fatal("a refused delete changed the document")
	}
}

func TestRemoveByPrefix_RefusesPartSeparator(t *testing.T) {
	db := openTokens(t, ":memory:")
	defer db.Close()
	if _, err := db.RemoveByPrefix(context.Background(), "doc||"); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("err = %v", err)
	}
}

func TestRemoveByPrefix_MatchesDocumentsNotParts(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	text := longText("w", 100)
	if err := db.Add(ctx, "doc", text); err != nil {
		t.Fatal(err)
	}
	before := stored(db)
	n, err := db.RemoveByPrefix(ctx, "doc|")
	if err != nil || n != 0 {
		t.Fatalf("RemoveByPrefix = %d, %v", n, err)
	}
	if got := stored(db); !reflect.DeepEqual(got, before) || mustGet(t, db, "doc") != text {
		t.Fatalf("stored %v, want %v", got, before)
	}
}

func TestAddWithAttrs_RefusesPositionAttrs(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	for _, name := range []string{"_start", "_end", "_line", "_line_end", "_heading", "_part"} {
		bad := Attrs{name: 1}
		docs := map[string]string{"a": "one", "b": "two"}
		attrs := map[string]Attrs{"b": bad}
		for method, err := range map[string]error{
			"AddWithAttrs":            db.AddWithAttrs(ctx, "a", "one", bad),
			"AddBatchWithAttrs":       db.AddBatchWithAttrs(ctx, docs, attrs),
			"AddTransactionWithAttrs": db.AddTransactionWithAttrs(ctx, docs, attrs),
		} {
			if !errors.Is(err, ErrInvalidOption) {
				t.Errorf("%s with %q = %v, want ErrInvalidOption", method, name, err)
			}
		}
	}
	if got := stored(db); len(got) != 0 {
		t.Fatalf("a refused write stored %v", got)
	}
	// Other underscore names stay the caller's.
	if err := db.AddWithAttrs(ctx, "a", "one", Attrs{"_source": "mine", "_page": 2}); err != nil {
		t.Fatal(err)
	}
}

func TestGetAttrs_Chunked(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	if err := db.AddWithAttrs(ctx, "doc", longText("w", 100), Attrs{"team": "core"}); err != nil {
		t.Fatal(err)
	}
	a, err := db.GetAttrs("doc")
	if err != nil || !reflect.DeepEqual(a, Attrs{"team": "core"}) {
		t.Fatalf("GetAttrs = %v, %v", a, err)
	}
	p, err := db.GetAttrs("doc||c1")
	if err != nil || p["team"] != "core" || p["_start"].(float64) <= 0 || p["_line"].(float64) <= 1 {
		t.Fatalf("part attrs = %v, %v", p, err)
	}
}

func TestReopen_ReplaysParts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "r.db")
	db := openTokens(t, path)
	a, b := longText("a", 100), longText("b", 90)
	if err := db.Add(ctx, "a", a); err != nil {
		t.Fatal(err)
	}
	if err := db.AddBatch(ctx, map[string]string{"b": b, "s": "tiny"}); err != nil {
		t.Fatal(err)
	}
	// Leave the log in place: replay, not a checkpoint, must restore the parts.
	db.mu.Lock()
	_ = db.docWAL.Close()
	db.docWAL = nil
	db.closed.Store(true)
	db.lock.release()
	db.lock = nil
	_ = db.engine.Close()
	db.mu.Unlock()

	check := func(db *DB, how string) {
		if mustGet(t, db, "a") != a || mustGet(t, db, "b") != b || mustGet(t, db, "s") != "tiny" {
			t.Fatalf("%s: documents differ", how)
		}
		if db.Count() != 3 || !reflect.DeepEqual(db.IDs(""), []string{"a", "b", "s"}) {
			t.Fatalf("%s: count %d ids %v", how, db.Count(), db.IDs(""))
		}
	}
	db = openTokens(t, path)
	check(db, "replay")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openTokens(t, path)
	defer db.Close()
	check(db, "checkpoint")
	if err := db.Add(ctx, "a", "replaced"); err != nil {
		t.Fatal(err)
	}
	if mustGet(t, db, "a") != "replaced" || db.Count() != 3 {
		t.Fatalf("replace after checkpoint: count %d", db.Count())
	}
}

func TestAddTransaction_LongDocAtomic(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	db := openTokens(t, path)
	defer db.Close()
	before := db.docWAL.Size()
	if err := db.AddTransaction(ctx, map[string]string{"x": longText("x", 100), "y": longText("y", 100)}); err != nil {
		t.Fatal(err)
	}
	if db.docWAL.Size() <= before || db.Count() != 2 {
		t.Fatalf("count %d", db.Count())
	}
}

func TestWithChunking_Disabled(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:", WithChunking(ChunkOptions{Disabled: true}))
	defer db.Close()
	if err := db.Add(ctx, "doc", longText("w", 200)); err != nil {
		t.Fatal(err)
	}
	if got := stored(db); !reflect.DeepEqual(got, []string{"doc"}) {
		t.Fatalf("stored ids = %v", got)
	}
}

func TestBM25Only_StoresWhole(t *testing.T) {
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Add(context.Background(), "doc", longText("w", 2000)); err != nil {
		t.Fatal(err)
	}
	if got := stored(db); !reflect.DeepEqual(got, []string{"doc"}) {
		t.Fatalf("stored ids = %v", got)
	}
}
