package index

import (
	"context"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/ann"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// panickingModel panics where the test asks it to.
type panickingModel struct {
	embedding.Embedder
	batch, query bool
}

func (m *panickingModel) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	if m.batch {
		panic("batch model")
	}
	return m.Embedder.EmbedBatch(ctx, texts)
}

func (m *panickingModel) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	if m.query {
		panic("query model")
	}
	return m.Embedder.Embed(ctx, text)
}

func panickingEngine(m *panickingModel) *Engine {
	m.Embedder = embedding.NewDeterministicEmbedder(384)
	cfg := config.DefaultConfig()
	cfg.WordVectors = false // they are embedded on the caller's goroutine
	return NewEngine(cfg, m, ranking.NewRRFRanker(0, 0), analysis.NewStandardAnalyzer())
}

// The two goroutines an engine runs a model on hand a panic back to the call.
func TestAModelPanicFailsTheCall(t *testing.T) {
	ctx := context.Background()
	t.Run("batch", func(t *testing.T) {
		e := panickingEngine(&panickingModel{batch: true})
		if err := e.AddBatch(ctx, []BatchDoc{{ID: "a", Text: "the ledger"}}); err == nil {
			t.Fatal("want an error")
		}
		// Nothing was written, so the engine carries on.
		if err := e.Add(ctx, "b", "the ledger"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("query", func(t *testing.T) {
		e := panickingEngine(&panickingModel{query: true})
		if err := e.Add(ctx, "a", "the ledger balances"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Search(ctx, "ledger"); err == nil {
			t.Fatal("want an error")
		}
	})
}

func waitFailed(t *testing.T, e *Engine) {
	t.Helper()
	for range 500 {
		if e.writable() != nil && !e.compacting.Load() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the engine did not stop writing")
}

// wantStopped checks that an engine that failed writes nothing more.
func wantStopped(t *testing.T, e *Engine, told *atomic.Bool, path string) {
	t.Helper()
	ctx := context.Background()
	if e.Add(ctx, "late", "text") == nil || e.Remove(ctx, "late") == nil {
		t.Error("a write was accepted")
	}
	if e.Save(path) == nil || e.Compact() == nil {
		t.Error("the files were written")
	}
	if !told.Load() {
		t.Error("the owner was not told")
	}
}

func TestAPanicInCompactionStopsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "z.db")
	e := newTestEngine()
	var told atomic.Bool // set on the job's goroutine
	e.OnPanic(func(error) { told.Store(true) })
	e.SetAutoCompact(false)
	t.Cleanup(func() { e.Close() })
	for i := range maxSegments + 1 {
		if err := e.Add(context.Background(), "d"+strconv.Itoa(i), "the ledger"); err != nil {
			t.Fatal(err)
		}
		if err := e.Save(path); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ZENITH_FAILPOINT", "panic:compact-after-segment")
	e.mu.Lock()
	e.autoCompact = true
	e.maybeCompactLocked()
	e.mu.Unlock()
	waitFailed(t, e)
	wantStopped(t, e, &told, path)
}

func TestAPanicSavingTheGraphStopsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "z.db")
	e := newTestEngine()
	var told atomic.Bool // set on the job's goroutine
	e.OnPanic(func(error) { told.Store(true) })
	t.Cleanup(func() { e.Close() })
	if err := e.Add(context.Background(), "a", "the ledger"); err != nil {
		t.Fatal(err)
	}
	if err := e.Save(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZENITH_FAILPOINT", "panic:ann-save")
	e.mu.Lock()
	e.ann, e.annChanges = ann.New(annM, annEFConstruction), 1
	e.maybeSaveANNAsyncLocked(true)
	e.mu.Unlock()
	e.annWG.Wait()
	// The lock WriteTo was reading under is free again.
	if !e.mu.TryLock() {
		t.Fatal("the engine lock is still held")
	}
	e.mu.Unlock()
	wantStopped(t, e, &told, path)
}

func TestAPanicBuildingTheGraphStopsWrites(t *testing.T) {
	e := newTestEngine()
	var told atomic.Bool // set on the job's goroutine
	e.OnPanic(func(error) { told.Store(true) })
	t.Setenv("ZENITH_FAILPOINT", "panic:ann-build")
	e.annWG.Add(1)
	go e.buildANN(&annBuild{}, nil)
	e.annWG.Wait()
	wantStopped(t, e, &told, filepath.Join(t.TempDir(), "z.db"))
}
