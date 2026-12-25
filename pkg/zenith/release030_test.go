package zenith_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// constEmbedder is a stand-in for a real model: same vector for every text.
type constEmbedder struct{}

func (constEmbedder) Embed(context.Context, string) ([]float32, error) {
	return []float32{1, 0, 0}, nil
}
func (constEmbedder) EmbedBatch(_ context.Context, t []string) ([][]float32, error) {
	out := make([][]float32, len(t))
	for i := range out {
		out[i] = []float32{1, 0, 0}
	}
	return out, nil
}
func (constEmbedder) Dimensions() int { return 3 }
func (constEmbedder) Name() string    { return "test:const" }

func keywordIndex(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "k.zdb")
	db, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(context.Background(), "a", "reset your password"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCompactRefusesAnOpenIndex(t *testing.T) {
	path := keywordIndex(t)
	db, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err := zenith.Compact(path); !errors.Is(err, zenith.ErrLocked) {
		t.Fatalf("Compact of an open index: %v, want ErrLocked", err)
	}
}

func TestKeywordIndexStillOpensOnceAModelExists(t *testing.T) {
	path := keywordIndex(t)
	for round := 0; round < 2; round++ {
		db, err := zenith.Open(path, zenith.WithEmbedder(constEmbedder{}))
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if db.Semantic() {
			t.Fatal("an index without vectors was opened as semantic")
		}
		res, err := db.Search(context.Background(), "password")
		if err != nil || len(res) != 1 {
			t.Fatalf("round %d: %v %v", round, res, err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	_, err := zenith.Open(path, zenith.WithEmbedder(constEmbedder{}), zenith.WithRequireSemantic())
	if !errors.Is(err, zenith.ErrSemanticUnavailable) {
		t.Fatalf("with RequireSemantic: %v", err)
	}
}

func TestEmptyKeywordIndexTakesTheModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "e.zdb")
	db, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = zenith.Open(path, zenith.WithEmbedder(constEmbedder{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.Semantic() {
		t.Fatal("an empty index should take the model")
	}
}

func TestMismatchNeverSaysDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.zdb")
	db, err := zenith.Open(path, zenith.WithEmbedder(constEmbedder{}))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(context.Background(), "a", "reset your password"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	_, err = zenith.Open(path, zenith.WithBM25Only())
	if !errors.Is(err, zenith.ErrEmbedderMismatch) || strings.Contains(err.Error(), "delete") {
		t.Fatalf("got %v", err)
	}
}

// A negative MinRelevance keeps every candidate; it must still say how
// relevant each one is.
func TestRetrieveKeepEverythingStillScores(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Add(context.Background(), "a", "reset your password"); err != nil {
		t.Fatal(err)
	}
	pc, err := db.Retrieve(context.Background(), "reset password", zenith.RetrieveOptions{MinRelevance: -1})
	if err != nil || len(pc.Citations) != 1 || pc.Citations[0].Relevance <= 0 {
		t.Fatalf("got %+v %v", pc.Citations, err)
	}
}

type brokenEmbedder struct{ panics bool }

func (b brokenEmbedder) Embed(context.Context, string) ([]float32, error) {
	if b.panics {
		panic("model exploded")
	}
	return nil, errors.New("model is down")
}
func (b brokenEmbedder) EmbedBatch(ctx context.Context, t []string) ([][]float32, error) {
	_, err := b.Embed(ctx, "")
	return nil, err
}
func (brokenEmbedder) Dimensions() int { return 8 }

func TestRequiredSemanticDoesNotFailSilently(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithEmbedder(brokenEmbedder{}), zenith.WithRequireSemantic())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Add(context.Background(), "a", "text"); !errors.Is(err, zenith.ErrEmbedding) {
		t.Errorf("Add: %v", err)
	}
	if _, err := db.Search(context.Background(), "text"); !errors.Is(err, zenith.ErrEmbedding) {
		t.Errorf("Search: %v", err)
	}
}

func TestClosedAfterPanicSaysWhy(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithEmbedder(brokenEmbedder{panics: true}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_ = db.Add(context.Background(), "a", "text")
	_, _, err = db.Get("a")
	if !errors.Is(err, zenith.ErrClosed) || !strings.Contains(err.Error(), "model exploded") {
		t.Errorf("err = %v", err)
	}
}
