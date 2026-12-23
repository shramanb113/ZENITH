package index

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

// tiedDocs has documents whose passages score alike, so names break the ties,
// and an identifier, so every name-using step of grouped fusion runs.
func tiedDocs() []groupDoc {
	var docs []groupDoc
	for d := range 12 {
		for c := range 3 {
			docs = append(docs, groupDoc{fmt.Sprintf("d%02d||c%d", d, c), "zebra ERR_TOKEN_EXPIRED notes", []float32{1, 0}})
		}
		docs = append(docs, groupDoc{fmt.Sprintf("solo%02d", d), "zebra token expired", []float32{1, 0}})
	}
	return docs
}

// Grouped results are the same to the bit whether names come from memory or
// from a segment.
func TestGroupFuse_SameResultsFromSegments(t *testing.T) {
	mem := groupEngine(t, tiedDocs(), true, 0)
	dir := t.TempDir() // before the engine, so that it is removed after the close
	seg := groupEngine(t, tiedDocs(), true, 0)
	if err := seg.Save(filepath.Join(dir, "g.db")); err != nil {
		t.Fatal(err)
	}
	if len(seg.segs) == 0 || len(seg.idMapping) != 0 {
		t.Fatalf("segments %d, names still in memory %d", len(seg.segs), len(seg.idMapping))
	}
	for _, fusion := range []string{"", "minmax:0.5"} {
		for _, agg := range []Aggregate{AggMax, AggSumBM25} {
			w := partsOnly
			w.Fusion, w.GroupAgg, w.Ident = fusion, agg, 1
			a, b := search(t, mem, "zebra ERR_TOKEN_EXPIRED", w), search(t, seg, "zebra ERR_TOKEN_EXPIRED", w)
			if len(a) == 0 || !reflect.DeepEqual(a, b) {
				t.Errorf("fusion %q agg %d: %v\nfrom a segment %v", fusion, agg, a, b)
			}
		}
	}
}
