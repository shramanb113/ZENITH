package segment

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeGroupDocs(t *testing.T, docs []DocIn) *Segment {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seg")
	w, err := Create(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	w.WriteDocs(len(docs), func(i int) DocIn { return docs[i] })
	w.WriteTerms(func() (TermIn, bool) { return TermIn{}, false })
	w.WriteFrags(func() (KeyIn, bool) { return KeyIn{}, false })
	w.WritePhon(func() (KeyIn, bool) { return KeyIn{}, false })
	w.WriteForward(len(docs), func(int) []TermFreq { return nil })
	w.WriteWords(0, nil)
	w.WriteDels(nil)
	if err := w.Finish([]byte("{}")); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Verify(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGroupVectors(t *testing.T) {
	docs := []DocIn{
		{ID: 1, Orig: "a", Vec: []uint16{1, 2}, Groups: []uint16{3, 4, 5, 6}},
		{ID: 2, Orig: "b", Vec: []uint16{7, 8}},
		{ID: 3, Orig: "c"},
		{ID: 4, Orig: "d", Vec: []uint16{9, 10}, Groups: []uint16{11, 12, 13, 14, 15, 16}},
	}
	s := writeGroupDocs(t, docs)
	for i, d := range docs {
		if got := s.Groups(i); !slices.Equal(got, d.Groups) {
			t.Errorf("row %d: Groups = %v, want %v", i, got, d.Groups)
		}
		if got := s.Vec(i); !slices.Equal(got, d.Vec) {
			t.Errorf("row %d: Vec = %v, want %v", i, got, d.Vec)
		}
	}
}

// A segment without group vectors has no group sections, so it is laid out as
// segments always were.
func TestGroupVectors_NoneWritesNoSections(t *testing.T) {
	s := writeGroupDocs(t, []DocIn{{ID: 1, Orig: "a", Vec: []uint16{1, 2}}})
	for _, kind := range []uint32{secGroupOffs, secGroupVecs} {
		if _, has := s.dir[kind]; has {
			t.Errorf("section %d written for a segment without groups", kind)
		}
	}
	if s.Groups(0) != nil {
		t.Error("Groups of a segment without groups is not nil")
	}
}

func TestGroupVectors_WrongLengthRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seg")
	w, err := Create(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	w.WriteDocs(1, func(int) DocIn { return DocIn{ID: 1, Groups: []uint16{1, 2, 3}} })
	if w.Err() == nil {
		t.Fatal("a group list that is not a whole number of vectors was accepted")
	}
	_ = os.Remove(path)
}
