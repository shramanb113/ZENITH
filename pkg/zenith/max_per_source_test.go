package zenith

import (
	"context"
	"reflect"
	"testing"
)

func TestRetrieve_MaxPerSource(t *testing.T) {
	ctx := context.Background()
	db := longDoc(t)
	if err := db.Add(ctx, "small", "tiny needle"); err != nil {
		t.Fatal(err)
	}
	// Repeats are kept, so that only the cap limits the long document.
	cited := func(maxPerSource int) map[string]int {
		pc, err := db.Retrieve(ctx, "needle", RetrieveOptions{
			MaxTokens: 100000, DuplicateThreshold: -1, MinRelevance: -1, MaxPerSource: maxPerSource})
		if err != nil {
			t.Fatal(err)
		}
		n := map[string]int{}
		for _, c := range pc.Citations {
			n[c.Source]++
		}
		return n
	}
	unlimited := cited(-1)
	if unlimited["doc"] < 3 || unlimited["small"] != 1 {
		t.Fatalf("unlimited cites %v, want several passages of doc and small", unlimited)
	}
	for n, want := range map[int]map[string]int{
		1: {"doc": 1, "small": 1},
		2: {"doc": 2, "small": 1},
		0: unlimited, // the default changes nothing
	} {
		if got := cited(n); !reflect.DeepEqual(got, want) {
			t.Errorf("MaxPerSource %d cites %v, want %v", n, got, want)
		}
	}
}
