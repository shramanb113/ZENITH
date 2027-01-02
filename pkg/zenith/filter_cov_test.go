package zenith_test

import (
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestFilterMatchesAttributes(t *testing.T) {
	attrs := zenith.Attrs{"tenant": "acme", "year": 2021, "tags": []any{"a", "b"}}
	for name, c := range map[string]struct {
		f    zenith.Filter
		want bool
	}{
		"zero value": {zenith.Filter{}, true},
		"eq":         {zenith.Eq("tenant", "acme"), true},
		"eq element": {zenith.Eq("tags", "b"), true},
		"range":      {zenith.Range("year", 2022, 2030), false},
		"not":        {zenith.Not(zenith.Eq("tenant", "acme")), false},
	} {
		if got := c.f.Matches(attrs); got != c.want {
			t.Errorf("%s = %v", name, got)
		}
	}
	if zenith.Eq("tenant", "acme").Matches(zenith.Attrs{"tenant": struct{}{}}) {
		t.Error("attributes that cannot be stored match nothing")
	}
}

func TestFilterJSONRoundTrip(t *testing.T) {
	want := zenith.And(zenith.Eq("tenant", "acme"), zenith.Not(zenith.Exists("draft")))
	data, err := want.JSON()
	if err != nil {
		t.Fatal(err)
	}
	got, err := zenith.FilterFromJSON(data)
	if err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	for _, a := range []zenith.Attrs{{"tenant": "acme"}, {"tenant": "acme", "draft": true}, {"tenant": "x"}} {
		if got.Matches(a) != want.Matches(a) {
			t.Errorf("%v differs after a round trip", a)
		}
	}
	all, err := zenith.Filter{}.JSON()
	if err != nil || string(all) != `{"op":"and"}` {
		t.Errorf("zero filter = %s, %v", all, err)
	}
	if _, err := zenith.FilterFromJSON([]byte(`{"op":"eq","field":"a","value":1,"max":2}`)); err == nil {
		t.Error("a key the operator does not read was accepted")
	}
}
