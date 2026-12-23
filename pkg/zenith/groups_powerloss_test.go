package zenith

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/fsx"
)

// A power cut at any point of writing, checkpointing and compacting leaves
// every recovered document with exactly the group vectors of its recovered
// text, and recovering them never asks the model.
func TestPowerLoss_SentenceVectors(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rec := fsx.NewRecorder(root)
	restore := fsx.SetHooks(rec)
	defer restore()

	open := func(dir string) (*DB, *groupEmbedder, error) {
		emb := &groupEmbedder{}
		db, err := Open(filepath.Join(dir, plName), WithEmbedder(emb), WithoutWordVectors())
		return db, emb, err
	}
	db, _, err := open(root)
	if err != nil {
		t.Fatal(err)
	}
	db.engine.SetAutoCompact(false)

	state := dbState{}
	states := []dbState{{}}
	var universe []string
	ack := func() {
		states = append(states, state.clone())
		rec.Mark("ack")
	}
	put := func(i, ver int) {
		t.Helper()
		id := fmt.Sprintf("d%d", i)
		text := groupedText(fmt.Sprintf("doc%dv%d", i, ver), 2+(i+ver)%3)
		if i%4 == 3 {
			text = fmt.Sprintf("doc%d version %d is one short group.", i, ver)
		}
		if err := db.Add(ctx, id, text); err != nil {
			t.Fatal(err)
		}
		state[id] = text
		if !slices.Contains(universe, id) {
			universe = append(universe, id)
		}
		ack()
	}
	del := func(i int) {
		t.Helper()
		id := fmt.Sprintf("d%d", i)
		if err := db.Delete(ctx, id); err != nil {
			t.Fatal(err)
		}
		delete(state, id)
		ack()
	}
	checkpoint := func(during func()) {
		t.Helper()
		db.mu.Lock()
		job, err := db.beginCheckpointLocked()
		db.mu.Unlock()
		if err != nil || job == nil {
			t.Fatalf("begin: %v %v", job, err)
		}
		during()
		if err := db.finishCheckpoint(job); err != nil {
			t.Fatal(err)
		}
	}

	for i := range 8 {
		put(i, 1)
	}
	checkpoint(func() {
		put(8, 1)
		put(1, 2) // replace a frozen document
		del(2)
	})
	put(9, 1)
	del(0) // a document in a segment
	put(3, 2)
	checkpoint(func() { put(10, 1) })
	if err := db.engine.Compact(); err != nil {
		t.Fatal(err)
	}
	if n := db.engine.SegmentCount(); n != 1 {
		t.Fatalf("%d segments after Compact", n)
	}
	put(11, 1)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	restore()

	recoverGroups := func(what, dir string, allowed ...dbState) {
		t.Helper()
		db, emb, err := open(dir)
		if err != nil {
			t.Fatalf("%s: Open failed: %v", what, err)
		}
		defer db.Close()
		got := dbState{}
		for _, id := range universe {
			if text, ok, _ := db.Get(id); ok {
				got[id] = text
				if g, want := db.engine.GroupsOf(id), wantGroups(text); !slices.Equal(g, want) {
					t.Fatalf("%s: %s recovered with %d group values, want %d", what, id, len(g), len(want))
				}
			}
		}
		if n := db.engine.Count(); n != len(got) {
			t.Fatalf("%s: index holds %d documents, %d of them known", what, n, len(got))
		}
		if len(emb.batches) != 0 {
			t.Fatalf("%s: recovery embedded %d batches", what, len(emb.batches))
		}
		for _, s := range allowed {
			if fmt.Sprint(s) == fmt.Sprint(got) { // fmt sorts map keys
				return
			}
		}
		t.Fatalf("%s: recovered %d documents matching no allowed state", what, len(got))
	}

	ops := rec.Ops()
	if len(ops) < 50 {
		t.Fatalf("only %d operations recorded", len(ops))
	}
	for k := 0; k <= len(ops); k++ {
		n := 0
		for _, m := range rec.Marks(k) {
			if m == "ack" {
				n++
			}
		}
		allowed := []dbState{states[n]}
		if n+1 < len(states) {
			allowed = append(allowed, states[n+1])
		}
		for _, mode := range []struct {
			name string
			p    fsx.Persistence
			seed int64
		}{{"nothing", fsx.Nothing, 0}, {"everything", fsx.Everything, 0}, {"torn", fsx.Torn, int64(k)*13 + 5}} {
			dst := filepath.Join(t.TempDir(), "crash")
			if err := rec.CrashState(k, mode.p, mode.seed, dst); err != nil {
				t.Fatal(err)
			}
			recoverGroups(fmt.Sprintf("cut after op %d/%d (%s)", k, len(ops), mode.name), dst, allowed...)
		}
	}
	t.Logf("checked %d simulated power cuts", 3*(len(ops)+1))
}
