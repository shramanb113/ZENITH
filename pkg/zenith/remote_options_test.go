package zenith_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// fakeAPI is an OpenAI-compatible server. A request holding "poison" fails.
type fakeAPI struct {
	mu     sync.Mutex
	inputs []string
	broken bool
	url    string
}

func startAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.broken || strings.Contains(strings.Join(req.Input, " "), "poison") {
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		f.inputs = append(f.inputs, req.Input...)
		var data []map[string]any
		for i, in := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": []float32{1, float32(len(in)%7) + 1, 1}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fakeAPI) setBroken(b bool) { f.mu.Lock(); f.broken = b; f.mu.Unlock() }

func (f *fakeAPI) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.inputs...)
}

func openWithAPI(t *testing.T, path, url string) *zenith.DB {
	t.Helper()
	db, err := zenith.Open(path, zenith.WithAPIEmbedder(url, "m", ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestWithAPIEmbedder(t *testing.T) {
	f := startAPI(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "z.db")
	open := func(model string) (*zenith.DB, error) {
		return zenith.Open(path, zenith.WithAPIEmbedder(f.url, model, "k"))
	}
	db, err := open("model-a")
	if err != nil {
		t.Fatal(err)
	}
	if !db.Semantic() {
		t.Error("Semantic() = false with a remote model")
	}
	if err := db.Add(ctx, "a", "alpha beta gamma"); err != nil {
		t.Fatal(err)
	}
	// Indexing sends documents, not every word of the vocabulary.
	if got := f.seen(); len(got) != 1 {
		t.Errorf("indexing one document sent %d texts: %q", len(got), got)
	}
	res, err := db.Search(ctx, "alpha")
	if err != nil || len(res) != 1 {
		t.Fatalf("Search = %v, %v", res, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	for name, opt := range map[string]zenith.Option{
		"model":           zenith.WithAPIEmbedder(f.url, "model-b", "k"),
		"provider":        zenith.WithOllama(f.url, "model-a"),
		"document prefix": zenith.WithAPIEmbedder(f.url, "model-a", "k", zenith.EmbedPrefixes("", "D ")),
	} {
		if _, err := zenith.Open(path, opt); !errors.Is(err, zenith.ErrEmbedderMismatch) {
			t.Errorf("opening with another %s: %v, want ErrEmbedderMismatch", name, err)
		}
	}

	db, err = open("model-a")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if res, err := db.Search(ctx, "zzzz"); err != nil || len(res) != 1 {
		t.Errorf("semantic search after reopening = %v, %v", res, err)
	}
}

func TestRemoteBatchIsAllOrNothing(t *testing.T) {
	db := openWithAPI(t, ":memory:", startAPI(t).url)
	ctx := context.Background()
	docs := map[string]string{"z": "poison"}
	for i := range 200 {
		docs[fmt.Sprintf("d%03d", i)] = fmt.Sprintf("document number %d", i)
	}
	if err := db.AddBatch(ctx, docs); !errors.Is(err, zenith.ErrEmbedding) {
		t.Fatalf("AddBatch = %v, want ErrEmbedding", err)
	}
	if n := db.Count(); n != 0 {
		t.Errorf("Count = %d after a failed batch", n)
	}

	// A failed replacement leaves the earlier version whole.
	if err := db.Add(ctx, "a", "first version"); err != nil {
		t.Fatal(err)
	}
	if err := db.Add(ctx, "a", "poison version"); err == nil {
		t.Fatal("Add of a rejected text succeeded")
	}
	if text, ok, err := db.Get("a"); err != nil || !ok || text != "first version" {
		t.Errorf("Get = %q, %v, %v", text, ok, err)
	}
}

func TestRemoteLongDocumentIsCut(t *testing.T) {
	f := startAPI(t)
	db := openWithAPI(t, ":memory:", f.url)
	long := strings.Repeat("Some sentence about storage engines. ", 400)
	if err := db.Add(context.Background(), "long", long); err != nil {
		t.Fatal(err)
	}
	if n := len(f.seen()); n < 3 {
		t.Errorf("a long document was sent as %d text(s)", n)
	}
	if db.Count() != 1 {
		t.Errorf("Count = %d", db.Count())
	}
}

// Relevance measures its noise floor with the model; if that fails the search
// must say so rather than judge by keywords alone.
func TestRemoteCalibrationFailureIsAnError(t *testing.T) {
	f := startAPI(t)
	db := openWithAPI(t, ":memory:", f.url)
	ctx := context.Background()
	if err := db.Add(ctx, "a", "alpha"); err != nil {
		t.Fatal(err)
	}
	// Caches the query vector, so that only the calibration can fail below.
	if _, err := db.Search(ctx, "alpha", zenith.WithoutRelevance()); err != nil {
		t.Fatal(err)
	}
	f.setBroken(true)
	if _, err := db.Search(ctx, "alpha"); !errors.Is(err, zenith.ErrEmbedding) {
		t.Errorf("Search = %v, want ErrEmbedding", err)
	}
	if _, err := db.Retrieve(ctx, "alpha", zenith.RetrieveOptions{}); !errors.Is(err, zenith.ErrEmbedding) {
		t.Errorf("Retrieve = %v, want ErrEmbedding", err)
	}
	f.setBroken(false)
	if res, err := db.Search(ctx, "alpha"); err != nil || len(res) != 1 {
		t.Fatalf("Search after recovery = %v, %v", res, err)
	}
}

// Vectors replayed from the log, with no request made, must survive a save.
func TestRemoteReplayKeepsVectors(t *testing.T) {
	f := startAPI(t)
	ctx := context.Background()
	dir := t.TempDir()
	path, killed := filepath.Join(dir, "z.db"), filepath.Join(dir, "k.db")
	if err := openWithAPI(t, path, f.url).Add(ctx, "a", "alpha"); err != nil {
		t.Fatal(err)
	}
	// The log as a killed process would leave it.
	log, err := os.ReadFile(path + ".wal")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(killed+".wal", log, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := openWithAPI(t, killed, f.url).Close(); err != nil {
		t.Fatal(err)
	}
	if res, err := openWithAPI(t, killed, f.url).Search(ctx, "zzzz"); err != nil || len(res) != 1 {
		t.Errorf("Search = %v, %v: the replayed vector was lost", res, err)
	}
}

// Too few probes reaching any document is not a model failure: the search
// falls back to the generic noise floor.
func TestRemoteUnmeasurableCorpusIsNotAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var data []map[string]any
		for i, in := range req.Input {
			v := []float32{1, 0}
			if strings.HasPrefix(in, "Q ") { // every query points away from every document
				v = []float32{-1, 0}
			}
			data = append(data, map[string]any{"index": i, "embedding": v})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	db, err := zenith.Open(":memory:", zenith.WithAPIEmbedder(srv.URL, "m", "", zenith.EmbedPrefixes("Q ", "")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	docs := map[string]string{}
	for i := range 60 {
		docs[fmt.Sprintf("d%02d", i)] = fmt.Sprintf("zyxwv%02d", i)
	}
	if err := db.AddBatch(context.Background(), docs); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Search(context.Background(), "zyxwv07"); err != nil {
		t.Errorf("Search = %v", err)
	}
}

func TestRemoteOptionConflicts(t *testing.T) {
	for name, opts := range map[string][]zenith.Option{
		"with a local model": {zenith.WithOllama("", ""), zenith.WithModel("gte-small")},
		"with keyword only":  {zenith.WithOllama("", ""), zenith.WithBM25Only()},
		"api without model":  {zenith.WithAPIEmbedder("", "", "")},
	} {
		if db, err := zenith.Open(":memory:", opts...); err == nil {
			db.Close()
			t.Errorf("%s: accepted", name)
		}
	}
}
