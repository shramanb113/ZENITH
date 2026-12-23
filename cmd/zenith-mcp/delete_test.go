package main

import (
	"strings"
	"testing"
)

func TestDeleteDocument(t *testing.T) {
	s := newTestMCPServer(t)
	tool := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		return toolCallResult(t, call(t, s, "tools/call", 1, map[string]any{"name": name, "arguments": args}))
	}
	// Ids are passed as they are: slashes and characters that a URL would
	// escape must reach the index unchanged.
	ids := []string{"notes/2024/plan.md", "a b?c=1&d#e", "50%2Foff", `C:\docs\x.txt`, "../up", "naïve/ünï"}
	for _, id := range ids {
		if text, isErr := tool("upsert_document", map[string]any{"collection": "kb", "id": id, "text": "text of " + id}); isErr {
			t.Fatalf("upsert %q: %s", id, text)
		}
	}
	tool("upsert_document", map[string]any{"collection": "kb", "id": "keep", "text": "stays"})

	for _, id := range ids {
		text, isErr := tool("delete_document", map[string]any{"collection": "kb", "id": id})
		if isErr || !strings.Contains(text, "deleted") {
			t.Fatalf("delete %q: text=%q isError=%v", id, text, isErr)
		}
		if text, isErr := tool("get_document", map[string]any{"collection": "kb", "id": id}); !isErr {
			t.Fatalf("%q still readable after delete: %q", id, text)
		}
	}
	if text, isErr := tool("get_document", map[string]any{"collection": "kb", "id": "keep"}); isErr || text != "stays" {
		t.Fatalf("another document was affected: text=%q isError=%v", text, isErr)
	}
	if text, _ := tool("list_collections", map[string]any{}); !strings.Contains(text, "kb: 1 document(s)") {
		t.Fatalf("document count not updated: %q", text)
	}

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"collection": "kb", "id": ids[0]}, "document not found"},
		{map[string]any{"collection": "nope", "id": "keep"}, "collection not found"},
		{map[string]any{"collection": "kb"}, "are required"},
		{map[string]any{"id": "keep"}, "are required"},
	} {
		text, isErr := tool("delete_document", tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Fatalf("delete %v: text=%q isError=%v, want error %q", tc.args, text, isErr, tc.want)
		}
	}
}
