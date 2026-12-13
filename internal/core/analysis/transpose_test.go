package analysis

import (
	"reflect"
	"sort"
	"testing"
)

func TestTranspositions_SwapEachAdjacentPairOnce(t *testing.T) {
	got := Transpositions("form")
	sort.Strings(got)
	want := []string{"fomr", "from", "ofrm"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestTranspositions_SkipsNoOpSwapsAndHandlesRunes(t *testing.T) {
	if got := Transpositions("aab"); len(got) != 1 || got[0] != "aba" {
		t.Errorf("aab -> %v, want [aba] (swapping equal letters changes nothing)", got)
	}
	if got := Transpositions("日本語"); len(got) != 2 {
		t.Errorf("multi-byte letters must swap as whole characters, got %v", got)
	}
	if got := Transpositions("a"); got != nil {
		t.Errorf("one letter -> %v, want nil", got)
	}
}
