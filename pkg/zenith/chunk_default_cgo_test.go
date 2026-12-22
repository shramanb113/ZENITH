//go:build cgo

package zenith

import "testing"

// The bundled model reads 512 tokens unless ChunkOptions.Window says otherwise.
func TestBundledModelReads512TokensByDefault(t *testing.T) {
	for _, tc := range []struct{ window, budget int }{{window: 0, budget: 510}, {window: 256, budget: 254}} {
		db, err := Open(":memory:", WithChunking(ChunkOptions{Window: tc.window}))
		if err != nil {
			t.Fatal(err)
		}
		if db.counter == nil {
			t.Skip("no bundled model")
		}
		if got := db.counter.TokenBudget(); got != tc.budget {
			t.Errorf("window %d: budget %d, want %d", tc.window, got, tc.budget)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
