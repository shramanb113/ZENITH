package zenith

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/fsx"
)

// A replace of a document stored in parts must never leave a mix of versions.
func TestPowerLoss_ChunkedReplace(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rec := fsx.NewRecorder(root)
	restore := fsx.SetHooks(rec)
	defer restore()

	db := openTokens(t, filepath.Join(root, plName))
	versions := []string{longText("a", 100), longText("b", 180), "short", longText("c", 70)}
	for _, v := range versions {
		if err := db.Add(ctx, "doc", v); err != nil {
			t.Fatal(err)
		}
		rec.Mark("ack")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	restore()

	ops := rec.Ops()
	for k := 0; k <= len(ops); k++ {
		acked := 0
		for _, m := range rec.Marks(k) {
			if m == "ack" {
				acked++
			}
		}
		for _, mode := range []fsx.Persistence{fsx.Nothing, fsx.Everything, fsx.Torn} {
			dst := filepath.Join(t.TempDir(), "crash")
			if err := rec.CrashState(k, mode, int64(k)*13+5, dst); err != nil {
				t.Fatal(err)
			}
			what := fmt.Sprintf("cut after op %d/%d, mode %v, %d acked", k, len(ops), mode, acked)
			db := openTokens(t, filepath.Join(dst, plName))
			got, found, err := db.Get("doc")
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			ok := !found && acked == 0
			for i := max(acked-1, 0); found && i <= acked && i < len(versions); i++ {
				ok = ok || got == versions[i]
			}
			// Nothing but the version Get returned may be stored.
			if n := db.Count(); found && n != 1 || !found && n != 0 {
				t.Fatalf("%s: count %d", what, n)
			}
			db.Close()
			if !ok {
				t.Fatalf("%s: found %v, %d bytes, matching neither allowed version", what, found, len(got))
			}
		}
	}
}
