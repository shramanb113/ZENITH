package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/segment"
)

// Any damaged byte in a segment must fail Load; it used to be read, and could
// crash the process in the middle of a search.
func TestDamagedSegmentFailsLoad(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a.db")
	w := newTestEngine()
	for i, text := range []string{"hello world", "another document about parsers", "segments and vectors"} {
		if err := w.AddDoc(ctx, BatchDoc{ID: string(rune('a' + i)), Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Save(path); err != nil {
		t.Fatal(err)
	}
	w.Close()
	segs, _ := filepath.Glob(path + ".seg-*")
	if len(segs) != 1 {
		t.Fatalf("segments: %v", segs)
	}
	good, err := os.ReadFile(segs[0])
	if err != nil {
		t.Fatal(err)
	}
	for off := 0; off < len(good); off += len(good)/97 + 1 {
		bad := append([]byte(nil), good...)
		bad[off] ^= 0x40
		if err := os.WriteFile(segs[0], bad, 0o600); err != nil {
			t.Fatal(err)
		}
		r := newTestEngine()
		// Only the zero padding between sections is not checksummed.
		if err := r.Load(path); !errors.Is(err, segment.ErrCorrupt) && !(err == nil && good[off] == 0) {
			t.Errorf("byte %d of %d damaged: Load = %v", off, len(good), err)
		}
		r.Close()
	}
}

// A panic while searching must come back as an error and leave no lock held.
func TestSearchPanicIsAnError(t *testing.T) {
	ctx := context.Background()
	e := newTestEngine()
	defer e.Close()
	if err := e.AddDoc(ctx, BatchDoc{ID: "a", Text: "hello world"}); err != nil {
		t.Fatal(err)
	}
	_, err := e.SearchWithFilter(ctx, "hello", func(Attrs) bool { panic("boom") })
	if !errors.Is(err, segment.ErrCorrupt) {
		t.Fatalf("err = %v", err)
	}
	if err := e.AddDoc(ctx, BatchDoc{ID: "b", Text: "planet"}); err != nil {
		t.Fatal(err)
	}
	if res, err := e.Search(ctx, "planet"); err != nil || len(res) == 0 {
		t.Fatalf("search after a panic: %v %v", res, err)
	}
}
