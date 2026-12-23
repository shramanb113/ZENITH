package index

import (
	"context"
	"slices"
	"testing"
)

type memJournal map[string][]byte

func (j memJournal) Put(_ context.Context, k, v []byte) error {
	j[string(k)] = slices.Clone(v)
	return nil
}
func (j memJournal) Delete(_ context.Context, k []byte) error { delete(j, string(k)); return nil }

func TestJournal_CarriesGroups(t *testing.T) {
	ctx := context.Background()
	e := diffEngine()
	defer e.Close()
	j := memJournal{}
	e.SetDocumentJournal(j)
	g := testGroups(t, e, "a", 3)
	for _, attrs := range []Attrs{nil, {"k": {Kind: AttrString, S: "v"}}} {
		vec := []float32{0.25, 0.5, 1}
		if err := e.AddDoc(ctx, BatchDoc{ID: "a", Text: "kubernetes cluster", Vector: vec, Attrs: attrs, Groups: g}); err != nil {
			t.Fatal(err)
		}
		if got := JournalGroups(j["a"]); !slices.Equal(got, g) {
			t.Fatalf("journalled groups = %d values, want %d", len(got), len(g))
		}
		text, gotVec, gotAttrs := DecodeJournalValue(j["a"])
		if text != "kubernetes cluster" || !slices.Equal(gotVec, vec) || len(gotAttrs) != len(attrs) {
			t.Fatalf("decoded %q %v %v", text, gotVec, gotAttrs)
		}
	}
}

func TestJournal_GroupsEdgeCases(t *testing.T) {
	plain := encodeJournalValue("text", []float32{1}, nil)
	if !slices.Equal(withJournalGroups(plain, nil), plain) || JournalGroups(plain) != nil {
		t.Fatal("a value without groups must be unchanged")
	}
	full := withJournalGroups(plain, []uint16{1, 2})
	for n := range len(full) {
		DecodeJournalValue(full[:n])
		JournalGroups(full[:n])
	}
	old := groupVersion
	groupVersion++
	defer func() { groupVersion = old }()
	if JournalGroups(full) != nil {
		t.Fatal("groups of another grouping rule were read")
	}
	if text, vec, _ := DecodeJournalValue(full); text != "text" || len(vec) != 1 {
		t.Fatalf("the rest of the value must still decode, got %q %v", text, vec)
	}
}
