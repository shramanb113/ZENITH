package main

import (
	"math"
	"strings"
	"testing"
)

func TestAddressIndexingIsQueuedAsAWrite(t *testing.T) {
	if !writeTools["index_address"] {
		t.Error("index_address would run beside other writes")
	}
}

func TestSearchPastTheEndKeepsFacets(t *testing.T) {
	s := newTestMCPServer(t)
	for _, id := range []string{"a", "b"} {
		call(t, s, "tools/call", 1, map[string]any{"name": "upsert_document", "arguments": map[string]any{
			"collection": "c", "id": id, "text": "kettle water", "attrs": map[string]any{"team": "x"}}})
	}
	search := func(extra map[string]any) string {
		args := map[string]any{"collection": "c", "query": "kettle"}
		for k, v := range extra {
			args[k] = v
		}
		text, isError := toolCallResult(t, call(t, s, "tools/call", 2, map[string]any{"name": "search_collection", "arguments": args}))
		if isError {
			t.Fatal(text)
		}
		return text
	}
	if got := search(map[string]any{"offset": 2, "facets": []string{"team"}}); !strings.HasPrefix(got, "0 result(s):") || !strings.Contains(got, "team: x (2)") {
		t.Errorf("past the end: %q", got)
	}
	if got := search(map[string]any{"offset": 1, "limit": math.MaxInt}); !strings.Contains(got, "1 result(s)") {
		t.Errorf("huge limit: %q", got)
	}
}
