package zenith

import (
	"fmt"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// firstIsLast holds back the embedding of the first file (note 0) until that of
// the fourth (note 3) has begun, so that the files finish embedding out of order.
type firstIsLast struct {
	recordingEmbedder
	once   sync.Once
	fourth chan struct{}
	stuck  bool // the fourth never came while the first was being embedded
}

// A file of one passage is embedded with Embed, not EmbedBatch.
func (f *firstIsLast) Embed(ctx context.Context, text string) ([]float32, error) {
	f.order(text)
	return f.recordingEmbedder.Embed(ctx, text)
}

func (f *firstIsLast) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	f.order(strings.Join(texts, "\n"))
	return f.recordingEmbedder.EmbedBatch(ctx, texts)
}

func (f *firstIsLast) order(all string) {
	if strings.Contains(all, "note 3 ") {
		f.once.Do(func() { close(f.fourth) })
	}
	if strings.Contains(all, "note 0 ") {
		select {
		case <-f.fourth:
		case <-time.After(5 * time.Second):
			f.stuck = true
		}
	}
}

// asBuiltIn opens a DB that AddDir treats as one on the built-in model.
func asBuiltIn(t *testing.T) (*DB, *firstIsLast) {
	t.Helper()
	emb := &firstIsLast{fourth: make(chan struct{})}
	db, err := Open(":memory:", WithEmbedder(emb), WithoutWordVectors())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.opts.embedder, db.semantic = nil, true
	return db, emb
}

func storedFiles(db *DB) []string {
	var names []string
	for _, id := range db.IDs("") {
		name, _, _ := strings.Cut(filepath.Base(id), "#")
		names = append(names, name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func TestAddDirEmbedsFourFilesAtOnce(t *testing.T) {
	db, emb := asBuiltIn(t)
	rep, err := db.AddDir(context.Background(), textFiles(t, 8), FileMaxNew(100))
	if err != nil || rep.Added != 8 || len(rep.Failed) != 0 {
		t.Fatalf("rep = %+v, err = %v", rep, err)
	}
	if emb.stuck {
		t.Fatal("the fourth file was not embedded while the first was")
	}
}

func TestAddDirFillsTheLimitInWalkOrder(t *testing.T) {
	db, _ := asBuiltIn(t)
	rep, err := db.AddDir(context.Background(), textFiles(t, 8), FileMaxNew(2))
	if !errors.Is(err, ErrIndexFull) {
		t.Fatalf("err = %v, want ErrIndexFull", err)
	}
	if got := storedFiles(db); rep.Added != 2 || !slices.Equal(got, []string{"f00.txt", "f01.txt"}) {
		t.Errorf("added %d, stored %v, want the first two files", rep.Added, got)
	}
}

func TestAddDirStopsAtTheFileWhereItWasCancelled(t *testing.T) {
	db, _ := asBuiltIn(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	ctx = ContextWithProgress(ctx, func(int, int) {
		if calls++; calls == 3 {
			cancel()
		}
	})
	rep, err := db.AddDir(ctx, textFiles(t, 8))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want Canceled", err)
	}
	if got := storedFiles(db); rep.Added != 2 || !slices.Equal(got, []string{"f00.txt", "f01.txt"}) || calls != 3 {
		t.Errorf("added %d, stored %v, %d progress calls; want the first two files and 3 calls", rep.Added, got, calls)
	}
}

func TestAddDirReportsProgressFileByFile(t *testing.T) {
	db, _ := asBuiltIn(t)
	dir := t.TempDir()
	// Each file has its own number of passages, which shows in the totals.
	for i := range 6 {
		body := strings.Repeat("note "+string(rune('0'+i))+" about the ledger. ", 1+i*150)
		writeFile(t, filepath.Join(dir, "f"+string(rune('0'+i))+".txt"), body)
	}
	var totals []int
	ctx := ContextWithProgress(context.Background(), func(_, total int) { totals = append(totals, total) })
	if _, err := db.AddDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if len(totals) < 6 || !slices.IsSorted(totals) {
		t.Errorf("totals = %v, want one file's reports after another's", totals)
	}
}

func TestDirWorkers(t *testing.T) {
	custom, err := Open(":memory:", WithEmbedder(&recordingEmbedder{}))
	if err != nil {
		t.Fatal(err)
	}
	defer custom.Close()
	if n, ordered := custom.dirWorkers(); n != 1 || ordered {
		t.Errorf("custom embedder: %d, %v", n, ordered)
	}
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	want := 1
	if db.Semantic() {
		want = 4
	}
	if n, ordered := db.dirWorkers(); n != want || ordered != (want == 4) {
		t.Errorf("default model (semantic %v): %d, %v", db.Semantic(), n, ordered)
	}
}

// A callback that panics on a file still waiting its turn fails that file, as it
// does when files are added one by one; it does not end the process.
func TestAddDirSurvivesAPanickingHeldCallback(t *testing.T) {
	db, _ := asBuiltIn(t)
	calls := 0
	ctx := ContextWithProgress(context.Background(), func(int, int) {
		if calls++; calls > 1 {
			panic("progress callback")
		}
	})
	rep, err := db.AddDir(ctx, textFiles(t, 8), FileMaxNew(100))
	if got := fmt.Sprint(err, rep.Failed); !strings.Contains(got, "progress callback") {
		t.Fatalf("err and failed files = %s, want the callback's panic", got)
	}
}
