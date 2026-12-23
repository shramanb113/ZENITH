package index

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"
)

// testGroups makes n group vectors, distinct for each seed, in bagEmbedder's size.
func testGroups(t *testing.T, e *Engine, seed string, n int) []uint16 {
	t.Helper()
	vecs := make([][]float32, n)
	for i := range vecs {
		vecs[i] = e.EmbedText(context.Background(), seed+" "+diffVocab[i%len(diffVocab)])
	}
	g := EncodeGroups(vecs)
	if len(g) == 0 {
		t.Fatal("no groups encoded")
	}
	return g
}

func addGrouped(t *testing.T, e *Engine, id, text string, groups []uint16) {
	t.Helper()
	d := BatchDoc{ID: id, Text: text, Vector: e.EmbedText(context.Background(), text), Groups: groups}
	if err := e.AddDoc(context.Background(), d); err != nil {
		t.Fatal(err)
	}
}

func checkGroups(t *testing.T, stage string, e *Engine, want map[string][]uint16) {
	t.Helper()
	for id, g := range want {
		if got := e.GroupsOf(id); !slices.Equal(got, g) {
			t.Errorf("%s: GroupsOf(%s) has %d values, want %d (equal content required)", stage, id, len(got), len(g))
		}
	}
}

func TestGroups_LiveAndDieWithTheirDocument(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "g.db")
	e := diffEngine()
	defer func() { e.Close() }()

	want := map[string][]uint16{}
	put := func(id string, n int) {
		t.Helper()
		var g []uint16
		if n > 0 {
			g = testGroups(t, e, id, n)
		}
		addGrouped(t, e, id, id+" kubernetes cluster search", g)
		want[id] = g
	}
	del := func(id string) {
		t.Helper()
		if err := e.Remove(ctx, id); err != nil {
			t.Fatal(err)
		}
		want[id] = nil
	}

	put("kept", 2)
	put("plain", 0)
	put("replaced", 3)
	put("ungrouped-later", 3)
	put("deleted", 2)
	checkGroups(t, "delta", e, want)

	froze, _, err := e.BeginCheckpoint(path)
	if err != nil || !froze {
		t.Fatalf("BeginCheckpoint: %v %v", froze, err)
	}
	checkGroups(t, "frozen", e, want)
	put("replaced", 4)
	del("deleted")
	put("new", 2)
	checkGroups(t, "written over a frozen layer", e, want)
	if err := e.FinishCheckpoint(path); err != nil {
		t.Fatal(err)
	}
	checkGroups(t, "first segment", e, want)

	put("ungrouped-later", 0)
	if err := e.Save(path); err != nil {
		t.Fatal(err)
	}
	checkGroups(t, "two segments", e, want)

	reload := func(stage string) {
		t.Helper()
		e.Close()
		e = mustLoad(t, path)
		checkGroups(t, stage, e, want)
	}
	reload("reopened")
	del("kept")
	put("plain", 2)
	if err := e.Save(path); err != nil {
		t.Fatal(err)
	}
	if e.SegmentCount() < 2 {
		t.Fatalf("%d segments, the test needs several to compact", e.SegmentCount())
	}
	put("unflushed", 2)

	export := filepath.Join(t.TempDir(), "export.db")
	if err := e.Save(export); err != nil {
		t.Fatal(err)
	}
	x := mustLoad(t, export)
	checkGroups(t, "exported copy", x, want)

	if err := e.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := e.Compact(); err != nil {
		t.Fatal(err)
	}
	if e.SegmentCount() != 1 {
		t.Fatalf("%d segments after Compact", e.SegmentCount())
	}
	checkGroups(t, "compacted", e, want)
	reload("compacted and reopened")
	if err := Verify(path); err != nil {
		t.Fatal(err)
	}
}

// Group vectors made under another grouping rule describe pieces this build
// cannot recompute, so they are ignored, and compaction drops them.
func TestGroups_OtherVersionIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.db")
	e := diffEngine()
	old := groupVersion
	groupVersion = old + 1
	addGrouped(t, e, "a", "kubernetes cluster", testGroups(t, e, "a", 2))
	err := e.Save(path)
	groupVersion = old
	e.Close()
	if err != nil {
		t.Fatal(err)
	}

	e = mustLoad(t, path)
	if g := e.GroupsOf("a"); g != nil {
		t.Fatalf("groups of version %d were loaded", old+1)
	}
	g := testGroups(t, e, "b", 2)
	addGrouped(t, e, "b", "docker container", g)
	if err := e.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := e.Compact(); err != nil {
		t.Fatal(err)
	}
	// Were a's groups copied, the merged segment's version would now vouch for them.
	checkGroups(t, "compacted", e, map[string][]uint16{"a": nil, "b": g})
}

// Groups without a usable document vector, or of another size, are dropped
// rather than stored.
func TestGroups_UnusableAreDropped(t *testing.T) {
	ctx := context.Background()
	e := diffEngine()
	defer e.Close()
	g := testGroups(t, e, "x", 2)
	if err := e.AddDoc(ctx, BatchDoc{ID: "novec", Text: "kubernetes", Groups: g}); err != nil {
		t.Fatal(err)
	}
	addGrouped(t, e, "short", "docker", g[:len(g)-1])
	if e.GroupsOf("novec") != nil || e.GroupsOf("short") != nil {
		t.Fatal("unusable groups were stored")
	}
	if EncodeGroups([][]float32{{1, 0}, nil}) != nil || EncodeGroups([][]float32{{1, 0}, {1}}) != nil || EncodeGroups(nil) != nil {
		t.Fatal("EncodeGroups accepted a missing or uneven vector")
	}
}

func TestGroups_AddBatch(t *testing.T) {
	ctx := context.Background()
	e := diffEngine()
	defer e.Close()
	g := testGroups(t, e, "b", 3)
	if err := e.AddBatch(ctx, []BatchDoc{{ID: "a", Text: "kubernetes", Groups: g}, {ID: "b", Text: "docker"}}); err != nil {
		t.Fatal(err)
	}
	checkGroups(t, "batch", e, map[string][]uint16{"a": g, "b": nil})
}

// The second pass raises a document to its best group, for the leading
// vector candidates only.
func TestSearch_GroupRescore(t *testing.T) {
	ctx := context.Background()
	e := diffEngine()
	defer e.Close()
	query := []float32{1, 0}
	// Document i scores less the larger i is, by its own vector.
	for i := range groupCandidates + 2 {
		d := BatchDoc{ID: fmt.Sprintf("d%03d", i), Text: "kubernetes", Vector: []float32{1, 0.1 + float32(i)/100}}
		if i == groupCandidates-1 || i == groupCandidates {
			d.Groups = EncodeGroups([][]float32{{0, 1}, {1, 0}})
		}
		if err := e.AddDoc(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	scores, err := e.vectorPass(ctx, query, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := maps.Clone(scores)
	e.rescoreByGroups(query, scores)
	in, out := internalDocID(fmt.Sprintf("d%03d", groupCandidates-1)), internalDocID(fmt.Sprintf("d%03d", groupCandidates))
	if scores[in] < 0.999 {
		t.Errorf("the last candidate within the cut scores %v, want its group's 1", scores[in])
	}
	if scores[out] != before[out] {
		t.Errorf("a candidate beyond the cut was rescored: %v, was %v", scores[out], before[out])
	}
	for id, s := range scores {
		if id != in && s != before[id] {
			t.Fatalf("document without groups rescored: %v, was %v", s, before[id])
		}
	}
}

// Stored groups are the engine's own: a caller may reuse its buffer.
func TestGroups_StoredCopy(t *testing.T) {
	e := diffEngine()
	defer e.Close()
	g := testGroups(t, e, "copy", 2)
	want := slices.Clone(g)
	addGrouped(t, e, "a", "kubernetes cluster search", g)
	clear(g)
	checkGroups(t, "after the caller reused its slice", e, map[string][]uint16{"a": want})
}
