package zenith

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// groupEmbedder gives every text a vector that depends on its content, and
// records batches. It can fail batches that hold a marker.
type groupEmbedder struct {
	mu      sync.Mutex
	batches [][]string
	failOn  string
}

func groupTestVector(text string) []float32 {
	v := []float32{1, 0, 0}
	for _, r := range text {
		v[1] += float32(r % 7)
		v[2] += float32(r % 3)
	}
	return v
}

func (e *groupEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return groupTestVector(text), nil
}

func (e *groupEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.batches = append(e.batches, slices.Clone(texts))
	out := make([][]float32, len(texts))
	for i, t := range texts {
		if e.failOn != "" && strings.Contains(t, e.failOn) && len(strings.Fields(t)) < 45 {
			return nil, errors.New("model is down")
		}
		out[i] = groupTestVector(t)
	}
	return out, nil
}

func (*groupEmbedder) Dimensions() int { return 3 }

// groupedText is a passage of n two-sentence groups, each starting with name.
func groupedText(name string, n int) string {
	var s []string
	for i := range n {
		for _, half := range []string{"opens", "closes"} {
			s = append(s, name+strings.Repeat(" filler", 16)+" "+half+" group "+string(rune('a'+i))+".")
		}
	}
	return strings.Join(s, " ")
}

func wantGroups(text string) []uint16 {
	var vecs [][]float32
	for _, g := range retrieval.SentenceGroups(text) {
		vecs = append(vecs, groupTestVector(g))
	}
	return index.EncodeGroups(vecs)
}

func openGroupDB(t *testing.T, path string, opts ...Option) (*DB, *groupEmbedder) {
	t.Helper()
	emb := &groupEmbedder{}
	db, err := Open(path, append([]Option{WithEmbedder(emb), WithoutWordVectors()}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, emb
}

func checkStoredGroups(t *testing.T, db *DB, id, text string) {
	t.Helper()
	if got, want := db.engine.GroupsOf(id), wantGroups(text); !slices.Equal(got, want) {
		t.Errorf("%s: %d group values stored, want %d", id, len(got), len(want))
	}
}

func TestSentenceVectors_EveryWritePath(t *testing.T) {
	ctx := context.Background()
	db, _ := openGroupDB(t, ":memory:")
	two, three := groupedText("alpha", 2), groupedText("beta", 3)

	if err := db.Add(ctx, "add", two); err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(ctx, "attrs", three, Attrs{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddBatch(ctx, map[string]string{"b1": two, "b2": three, "short": "one short text."}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddTransaction(ctx, map[string]string{"tx": three}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte(three), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := db.AddFile(ctx, file, FileID("file")); err != nil || n != 1 {
		t.Fatalf("AddFile = %d, %v", n, err)
	}
	if len(wantGroups(two)) != 2*3 || len(wantGroups(three)) != 3*3 {
		t.Fatalf("test texts have %d and %d group values", len(wantGroups(two)), len(wantGroups(three)))
	}
	for id, text := range map[string]string{"add": two, "attrs": three, "b1": two, "b2": three, "tx": three} {
		checkStoredGroups(t, db, id, text)
	}
	stored, _ := db.engine.GetText("file#c0")
	checkStoredGroups(t, db, "file#c0", stored)
	if g := db.engine.GroupsOf("short"); g != nil {
		t.Errorf("a passage of one group stored %d values", len(g))
	}
}

// Group texts are embedded in batches ordered by their content, so that a
// model whose output depends on the batch builds the same index every time.
func TestSentenceVectors_BatchesAreSorted(t *testing.T) {
	ctx := context.Background()
	db, emb := openGroupDB(t, ":memory:")
	if err := db.AddBatch(ctx, map[string]string{"z": groupedText("zz", 40), "a": groupedText("a", 40)}); err != nil {
		t.Fatal(err)
	}
	var pieces []string
	for _, b := range emb.batches {
		if strings.Contains(b[0], "group") && len(strings.Fields(b[0])) < 45 {
			pieces = append(pieces, b...)
		}
	}
	if len(pieces) != 80 {
		t.Fatalf("%d pieces embedded, want 80", len(pieces))
	}
	if !slices.IsSortedFunc(pieces, func(a, b string) int {
		if d := len(a) - len(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	}) {
		t.Error("group texts were not embedded in sorted order")
	}
}

// A failed group embedding must not lose the document.
func TestSentenceVectors_FailureKeepsDocument(t *testing.T) {
	ctx := context.Background()
	db, emb := openGroupDB(t, ":memory:")
	text := groupedText("gamma", 3)
	// The passage embeds (one text, by Embed); its groups, in a batch, do not.
	emb.failOn = "closes group"
	if err := db.Add(ctx, "doc", text); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.Get("doc"); !ok {
		t.Fatal("the document was lost")
	}
	if g := db.engine.GroupsOf("doc"); g != nil {
		t.Errorf("%d group values stored after the model failed", len(g))
	}
}

func TestSentenceVectors_Off(t *testing.T) {
	ctx := context.Background()
	for name, opts := range map[string][]Option{
		"WithoutSentenceVectors": {WithoutSentenceVectors()},
	} {
		db, emb := openGroupDB(t, ":memory:", opts...)
		if err := db.Add(ctx, "doc", groupedText("delta", 3)); err != nil {
			t.Fatal(err)
		}
		if g := db.engine.GroupsOf("doc"); g != nil || len(emb.batches) != 0 {
			t.Errorf("%s: %d group values, %d batches", name, len(g), len(emb.batches))
		}
	}
}
