package evalrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestOpen_UsesTheChunkingGiven(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.txt")
	if err := os.WriteFile(path, []byte(strings.Repeat("one two three four five.\n", 200)), 0o600); err != nil {
		t.Fatal(err)
	}
	passages := func(c zenith.ChunkOptions) int {
		db, err := open(Options{Chunking: c}, config{name: "bm25", bm25: true}, ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		n, err := db.AddFile(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := passages(zenith.ChunkOptions{}); n < 2 {
		t.Errorf("default: %d passages, want several", n)
	}
	if n := passages(zenith.ChunkOptions{Disabled: true, MaxTokens: 1 << 30}); n != 1 {
		t.Errorf("whole: %d passages, want 1", n)
	}
}
