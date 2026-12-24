package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestReadDocumentTakesACitation(t *testing.T) {
	mgr, tool := harness(t, toolOptions{})
	p := writeSource(t, t.TempDir(), "auth.go")
	addFile(t, mgr, "c", p)

	for name, id := range map[string]string{
		"forward slashes":            filepath.ToSlash(p),
		"cited lines":                p + ":127-129",
		"cited with forward slashes": filepath.ToSlash(p) + ":127-129",
	} {
		args := map[string]any{"collection": "c", "id": id}
		if !strings.Contains(id, ":127-129") {
			args["start_line"], args["end_line"] = 127, 129
		}
		got, isErr := tool("read_document", args)
		if isErr || !strings.Contains(got, "lines 127-129") || !strings.HasSuffix(got, "func handler42() {\n\tuse(token42)\n}") {
			t.Errorf("%s: %q", name, got)
		}
	}
	// Lines asked for by argument win over the cited ones.
	got, isErr := tool("read_document", map[string]any{"collection": "c", "id": p + ":127-129", "start_line": 1, "end_line": 3})
	if isErr || !strings.Contains(got, "lines 1-3") {
		t.Errorf("explicit lines: %q", got)
	}
}

func TestReadDocumentPrefersAnExactID(t *testing.T) {
	_, tool := harness(t, toolOptions{})
	for id, text := range map[string]string{"notes": "one\ntwo\nthree", "notes:2-3": "its own text"} {
		if got, isErr := tool("upsert_document", map[string]any{"collection": "c", "id": id, "text": text}); isErr {
			t.Fatal(got)
		}
	}
	got, isErr := tool("read_document", map[string]any{"collection": "c", "id": "notes:2-3"})
	if isErr || !strings.HasSuffix(got, "its own text") {
		t.Errorf("got %q", got)
	}
}

func TestListCollectionsCountsDocuments(t *testing.T) {
	mgr, tool := harness(t, toolOptions{})
	dir := t.TempDir()
	addFile(t, mgr, "c", writeSource(t, dir, "a.go"))
	if _, err := mgr.AddFile(t.Context(), "c", writeSource(t, dir, "b.go")); err != nil {
		t.Fatal(err)
	}
	// A caller's own id shaped like a passage is a document of its own.
	for _, id := range []string{"note", "note#c1"} {
		if got, isErr := tool("upsert_document", map[string]any{"collection": "c", "id": id, "text": "remember this"}); isErr {
			t.Fatal(got)
		}
	}
	got, isErr := tool("list_collections", map[string]any{})
	if isErr || !strings.Contains(got, "4 document(s)") {
		t.Errorf("got %q", got)
	}
}
