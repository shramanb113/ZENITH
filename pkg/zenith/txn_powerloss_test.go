package zenith

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/fsx"
)

// A multi-document transaction is all-or-nothing across a power cut: after
// recovery the index holds either every document of the transaction or none of
// them, never a prefix. Seam: the public DB API (AddTransaction/RemoveBatch)
// plus a real reopen of the crash image.
func TestPowerLoss_TransactionsAreAtomic(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rec := fsx.NewRecorder(root)
	restore := fsx.SetHooks(rec)
	defer restore()

	db, err := Open(filepath.Join(root, plName), WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}

	state := dbState{}
	states := []dbState{{}}
	var universe []string
	seen := map[string]bool{}
	ack := func() {
		states = append(states, state.clone())
		rec.Mark("ack")
	}

	for tx := 0; tx < 4; tx++ {
		docs := map[string]string{}
		for j := 0; j < 3; j++ {
			id := fmt.Sprintf("t%d-%d", tx, j)
			docs[id] = plDocText(tx*10+j, 1) + " " + strings.Repeat("padding words fill pages ", 400)
		}
		if err := db.AddTransaction(ctx, docs); err != nil {
			t.Fatal(err)
		}
		for id, txt := range docs {
			state[id] = txt
			if !seen[id] {
				seen[id] = true
				universe = append(universe, id)
			}
		}
		ack()
	}
	if err := db.RemoveBatch(ctx, []string{"t0-0", "t0-1", "t0-2"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"t0-0", "t0-1", "t0-2"} {
		delete(state, id)
	}
	ack()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	restore()

	ops := rec.Ops()
	checked := 0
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
		}{
			{"nothing-unsynced-survives", fsx.Nothing, 0},
			{"everything-survives", fsx.Everything, 0},
			{"torn", fsx.Torn, int64(k)*13 + 5},
			{"torn-b", fsx.Torn, int64(k)*29 + 11},
		} {
			dst := filepath.Join(t.TempDir(), "crash")
			if err := rec.CrashState(k, mode.p, mode.seed, dst); err != nil {
				t.Fatal(err)
			}
			recoverAndCompare(t, fmt.Sprintf("cut after op %d/%d (%s), %d acked", k, len(ops), mode.name, n), dst, universe, allowed...)
			checked++
		}
	}
	t.Logf("checked %d simulated power cuts", checked)
}
