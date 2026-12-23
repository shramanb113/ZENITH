package zenith

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
)

// RelativeFloor judges a passage against the best candidate of the same query
// instead of against MinRelevance; EmptyBelow still answers "nothing" when even
// the best one is weak.
func TestRetrieve_RelativeFloor(t *testing.T) {
	ctx := context.Background()
	db := openRetrieveDB(t)
	for id, text := range map[string]string{
		"both": "Refund window: items may be returned within thirty days.",
		"one":  "The kitchen window was cleaned on Friday by the caretaker.",
		"none": "PostgreSQL is a relational database.",
	} {
		if err := db.Add(ctx, id, text); err != nil {
			t.Fatal(err)
		}
	}
	const query = "refund window policy for annual subscriptions"
	cited := func(ro RetrieveOptions) []string {
		t.Helper()
		pc, err := db.Retrieve(ctx, query, ro)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, c := range pc.Citations {
			ids = append(ids, c.ID)
		}
		slices.Sort(ids)
		return ids
	}
	rel := map[string]float64{}
	rs, err := db.Search(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		rel[r.ID] = r.Relevance
	}
	best, second := rel["both"], rel["one"]
	if !(best > second && second > 0) {
		t.Fatalf("fixture: want relevance both > one > 0, got %v", rel)
	}
	ratio := second / best

	// A floor no passage reaches, so that only the relative rule can keep one.
	strict := math.Nextafter(1, 2)
	for _, c := range []struct {
		name string
		ro   RetrieveOptions
		want []string
	}{
		{"off", RetrieveOptions{MinRelevance: strict}, nil},
		{"keeps those near the best", RetrieveOptions{MinRelevance: strict, RelativeFloor: ratio * 0.99}, []string{"both", "one"}},
		{"drops those far below it", RetrieveOptions{MinRelevance: -1, RelativeFloor: math.Min(1, ratio*1.01)}, []string{"both"}},
		{"1 keeps the best only", RetrieveOptions{RelativeFloor: 1}, []string{"both"}},
		{"best above EmptyBelow", RetrieveOptions{RelativeFloor: 1, EmptyBelow: best * 0.99}, []string{"both"}},
		{"best below EmptyBelow", RetrieveOptions{RelativeFloor: 1, EmptyBelow: math.Min(1, best*1.01)}, nil},
		{"EmptyBelow alone does nothing", RetrieveOptions{MinRelevance: -1, EmptyBelow: 1}, []string{"both", "one"}},
	} {
		got := cited(c.ro)
		// "none" matches no query word; whether it is a candidate at all is the
		// search's business, not the floor's.
		got = slices.DeleteFunc(got, func(id string) bool { return id == "none" })
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: cited %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRetrieve_RejectsBadFloors(t *testing.T) {
	db := openRetrieveDB(t)
	for _, ro := range []RetrieveOptions{
		{RelativeFloor: -0.1}, {RelativeFloor: 1.1}, {RelativeFloor: math.NaN()},
		{EmptyBelow: -0.1}, {EmptyBelow: 1.1}, {EmptyBelow: math.NaN()},
	} {
		if _, err := db.Retrieve(context.Background(), "q", ro); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("relative floor %v, empty below %v: err = %v, want ErrInvalidOption", ro.RelativeFloor, ro.EmptyBelow, err)
		}
	}
}
