package sidecar

import (
	"reflect"
	"testing"
)

// max_per_source caps the passages cited from one document; omitted keeps all.
func TestRetrieveHTTP_MaxPerSource(t *testing.T) {
	_, ts, _, _ := newColTest(t, func(c *Config) { c.Key = "admin-key" })
	admin := map[string]string{"X-Zenith-Key": "admin-key"}
	do(t, ts, "POST", "/v1/collections", map[string]any{"id": "kb"}, admin)
	// Ids and a source of this shape are passages of one document in every
	// build; without CGo a long text is not cut into them.
	attrs := map[string]any{"source": "long"}
	put := map[string]any{"docs": []map[string]any{
		{"id": "long#c0", "text": "needle alpha bravo charlie", "attrs": attrs},
		{"id": "long#c1", "text": "needle delta echo foxtrot", "attrs": attrs},
		{"id": "long#c2", "text": "needle golf hotel india", "attrs": attrs},
		{"id": "short", "text": "needle juliet kilo lima"},
	}}
	if resp, body := do(t, ts, "PUT", "/v1/collections/kb/docs", put, admin); resp.StatusCode != 200 {
		t.Fatalf("put: %d %v", resp.StatusCode, body)
	}
	cited := func(extra map[string]any) map[any]int {
		req := map[string]any{"query": "needle", "min_relevance": -1}
		for k, v := range extra {
			req[k] = v
		}
		resp, body := do(t, ts, "POST", "/v1/collections/kb/retrieve", req, admin)
		if resp.StatusCode != 200 {
			t.Fatalf("retrieve: %d %v", resp.StatusCode, body)
		}
		out := map[any]int{}
		cites, _ := body["citations"].([]any)
		for _, c := range cites {
			out[c.(map[string]any)["source"]]++
		}
		return out
	}
	for _, tc := range []struct {
		extra map[string]any
		long  int
	}{
		{nil, 3},
		{map[string]any{"max_per_source": 1}, 1},
		{map[string]any{"max_per_source": 2}, 2},
		{map[string]any{"max_per_source": -1}, 3},
	} {
		want := map[any]int{"long": tc.long, "short": 1}
		if got := cited(tc.extra); !reflect.DeepEqual(got, want) {
			t.Errorf("%v cited %v, want %v", tc.extra, got, want)
		}
	}
}
