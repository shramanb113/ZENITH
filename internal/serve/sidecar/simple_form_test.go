package sidecar

import (
	"slices"
	"testing"
)

func TestSingleQueryAndSimpleFilter(t *testing.T) {
	s := newColServer(t, Config{Key: "k"})
	call(t, s, "POST", "/v1/collections", `{"id":"c"}`, nil)
	docs := `{"docs":[{"id":"a","text":"refund policy","attrs":{"tenant":"acme","year":2024}},
		{"id":"b","text":"refund rules","attrs":{"tenant":"other","year":2019}}]}`
	call(t, s, "PUT", "/v1/collections/c/docs", docs, nil)
	call(t, s, "PUT", "/v1/ns/n/docs", docs, nil)

	for _, base := range []string{"/v1/collections/c", "/v1/ns/n"} {
		for filter, want := range map[string][]string{
			`{"tenant":"acme"}`:                           {"a"},
			`{"tenant":["acme","other"]}`:                 {"a", "b"},
			`{"year":{"gte":2020}}`:                       {"a"},
			`{"tenant":{"not":"acme"}}`:                   {"b"},
			`{"op":"eq","field":"tenant","value":"acme"}`: {"a"},
			`{}`: {"a", "b"},
		} {
			var res queryOut
			code := call(t, s, "POST", base+"/search", `{"query":"refund","filter":`+filter+`}`, &res)
			var got []string
			for _, h := range res.Hits {
				got = append(got, h.ID)
			}
			slices.Sort(got)
			if code != 200 || !slices.Equal(got, want) {
				t.Errorf("%s filter %s: %d %v, want %v", base, filter, code, got, want)
			}
		}
		if code := call(t, s, "POST", base+"/search", `{"query":"refund","filter":{"year":{"above":1}}}`, nil); code != 400 {
			t.Error(base, "unknown operator:", code)
		}
	}
	var ret struct{ Citations []cite }
	call(t, s, "POST", "/v1/collections/c/retrieve", `{"query":"refund","filter":{"tenant":"other"},"min_relevance":-1}`, &ret)
	if len(ret.Citations) != 1 || ret.Citations[0].ID != "b" {
		t.Errorf("retrieve with a simple filter: %+v", ret.Citations)
	}
	if code := call(t, s, "POST", "/v1/collections/c/search", `{"query":"x","queries":[{"id":"q","text":"y"}]}`, nil); code != 400 {
		t.Error("both forms:", code)
	}
}
