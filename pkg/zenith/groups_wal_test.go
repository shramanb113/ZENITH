package zenith

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/index"
)

func TestWALValueCodec_Groups(t *testing.T) {
	attrs := index.Attrs{"k": {Kind: index.AttrString, S: "v"}}
	groups := []uint16{1, 2, 3, 4}
	for _, a := range []index.Attrs{nil, attrs} {
		plain := encodeWALValue("body", []float32{1, 2}, a)
		if !slices.Equal(withWALGroups(plain, nil), plain) {
			t.Fatal("a record without groups must be written as before")
		}
		body, got := splitWALGroups(withWALGroups(plain, groups))
		if !slices.Equal(body, plain) || !slices.Equal(got, groups) {
			t.Fatalf("split = %d bytes and %v, want %d bytes and %v", len(body), got, len(plain), groups)
		}
		if body, got := splitWALGroups(plain); !slices.Equal(body, plain) || got != nil {
			t.Fatalf("a record without groups split to %d bytes and %v", len(body), got)
		}
	}
	full := withWALGroups(encodeWALValue("body", []float32{1, 2}, attrs), groups)
	for n := range len(full) {
		body, _ := splitWALGroups(full[:n])
		decodeWALValue(body)
	}
	// Records of another grouping rule keep everything but the groups.
	other := slices.Clone(full)
	other[len(encodeWALValue("body", []float32{1, 2}, attrs))+1]++
	body, got := splitWALGroups(other)
	text, vec, gotAttrs := decodeWALValue(body)
	if got != nil || text != "body" || len(vec) != 2 || len(gotAttrs) != 1 {
		t.Fatalf("other version: groups %v, text %q, vec %v, attrs %v", got, text, vec, gotAttrs)
	}
}

// Replaying the log restores the group vectors without asking the model.
func TestWALReplay_RestoresGroups(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "g.db")
	emb := &countingEmbedder{}
	db, err := Open(path, WithEmbedder(emb), WithoutWordVectors())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	groups := index.EncodeGroups([][]float32{{1, 0, 0}, {0, 1, 0}})
	db.mu.Lock()
	err = db.writeLocked(ctx, []docWrite{
		{puts: []index.BatchDoc{{ID: "one", Text: "a first text", Vector: []float32{1, 1, 0}, Groups: groups}}},
		{puts: []index.BatchDoc{{ID: "two", Text: "a second text", Vector: []float32{1, 0, 1}, Groups: groups[:3]}}},
	}, false)
	db.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if got := db.engine.GroupsOf("one"); !slices.Equal(got, groups) {
		t.Fatalf("written: %v", got)
	}

	emb2 := &countingEmbedder{}
	again, err := Open(filepath.Join(copyDir(t, filepath.Dir(path)), "g.db"), WithEmbedder(emb2), WithoutWordVectors())
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if n := emb2.calls.Load(); n != 0 {
		t.Errorf("replay called the model %d times", n)
	}
	if got := again.engine.GroupsOf("one"); !slices.Equal(got, groups) {
		t.Errorf("replayed groups of one = %v, want %v", got, groups)
	}
	if got := again.engine.GroupsOf("two"); !slices.Equal(got, groups[:3]) {
		t.Errorf("replayed groups of two = %v, want %v", got, groups[:3])
	}
}
