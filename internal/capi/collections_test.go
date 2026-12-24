package capi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// do calls a collection method and returns its result, failing on an error reply.
func do(t *testing.T, method string, options map[string]any) map[string]any {
	t.Helper()
	r := raw(t, method, options)
	if r["ok"] != true {
		t.Fatalf("%s: %v", method, r["error"])
	}
	out, _ := r["result"].(map[string]any)
	return out
}

func raw(t *testing.T, method string, options map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(map[string]any{"options": options})
	if err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal([]byte(Call(method, string(b))), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCollectionIndexSearchReadRemove(t *testing.T) {
	home, src := t.TempDir(), t.TempDir()
	t.Cleanup(func() { do(t, "collection_close", nil) })
	with := func(m map[string]any) map[string]any {
		m["dir"], m["embedder"] = home, "keyword"
		if m["collection"] == nil {
			m["collection"] = "engineering"
		}
		return m
	}
	var b strings.Builder
	for i := 0; i < 100; i++ {
		b.WriteString("// nothing here\n")
	}
	b.WriteString("func refreshToken() { return status401 }\n")
	p := filepath.Join(src, "token.go")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	rep := do(t, "collection_index", with(map[string]any{"path": src, "metadata": map[string]any{"service": "auth"}}))
	if rep["added"] != 1.0 {
		t.Fatalf("index folder: %v", rep)
	}
	do(t, "collection_index", with(map[string]any{"documents": []any{
		map[string]any{"id": "n1", "text": "billing refresh token notes", "metadata": map[string]any{"service": "billing", "year": 2025}},
		map[string]any{"id": "n2", "text": "another refresh token note", "metadata": map[string]any{"service": "billing", "year": 2020}},
	}}))

	search := func(filters map[string]any, extra ...any) []any {
		o := map[string]any{"query": "refresh token status401", "filters": filters}
		for i := 0; i < len(extra); i += 2 {
			o[extra[i].(string)] = extra[i+1]
		}
		got := do(t, "collection_search", with(o))
		list, _ := got["sources"].([]any)
		return list
	}

	src1 := search(map[string]any{"service": "auth"})
	if len(src1) != 1 {
		t.Fatalf("equals filter: %v", src1)
	}
	s := src1[0].(map[string]any)
	if s["file"] == nil || s["start_line"] == nil || s["end_line"].(float64) != 101 || s["n"] != 1.0 {
		t.Errorf("source: %v", s)
	}
	if md := s["metadata"].(map[string]any); len(md) != 1 || md["service"] != "auth" {
		t.Errorf("metadata: %v", md)
	}
	if got := search(map[string]any{"service": []any{"billing"}, "year": map[string]any{"gte": 2024}}); len(got) != 1 || got[0].(map[string]any)["id"] != "n1" || got[0].(map[string]any)["file"] != nil {
		t.Errorf("list and range filter: %v", got)
	}
	if got := search(nil, "top_k", 2); len(got) != 2 {
		t.Errorf("top_k: %d sources", len(got))
	}

	r := do(t, "collection_read", with(map[string]any{"id": s["file"], "start_line": 101, "end_line": 101}))
	if r["text"] != "func refreshToken() { return status401 }" {
		t.Errorf("read: %v", r)
	}

	do(t, "collection_remove", with(map[string]any{"path": src}))
	do(t, "collection_remove", with(map[string]any{"id": "n1"}))
	if got := search(nil); len(got) != 1 {
		t.Errorf("after remove: %v", got)
	}

	for name, bad := range map[string]map[string]any{
		"traversal":          {"collection": "../x", "query": "a"},
		"missing collection": {"collection": "nope", "query": "a"},
		"bad filter":         {"query": "a", "filters": map[string]any{"year": map[string]any{"gt": 1}}},
		"bad mode":           {"query": "a", "mode": "semantic"},
	} {
		if r := raw(t, "collection_search", with(bad)); r["ok"] == true {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "nope.zdb")); err == nil {
		t.Error("searching a missing collection created it")
	}
}

func TestCollectionRemoveByTheIDSearchGave(t *testing.T) {
	home, src := t.TempDir(), t.TempDir()
	t.Cleanup(func() { do(t, "collection_close", nil) })
	with := func(m map[string]any) map[string]any {
		m["dir"], m["embedder"], m["collection"] = home, "keyword", "c"
		return m
	}
	p := filepath.Join(src, "a.go")
	if err := os.WriteFile(p, []byte("func quokka() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	do(t, "collection_index", with(map[string]any{"path": p}))
	do(t, "collection_index", with(map[string]any{"documents": []any{
		map[string]any{"id": "own", "text": "wombat notes", "metadata": map[string]any{"source": "wiki"}},
	}}))
	first := func(query string) map[string]any {
		list, _ := do(t, "collection_search", with(map[string]any{"query": query}))["sources"].([]any)
		if len(list) == 0 {
			return nil
		}
		return list[0].(map[string]any)
	}
	own := first("wombat")
	if own["id"] != "own" || own["file"] != nil || own["metadata"].(map[string]any)["source"] != "wiki" {
		t.Errorf("a document with its own source: %v", own)
	}
	do(t, "collection_remove", with(map[string]any{"id": first("quokka")["id"]}))
	if got := first("quokka"); got != nil {
		t.Errorf("still found after remove by id: %v", got)
	}
}

func TestCollectionIndexThatFailsCreatesNothing(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(func() { do(t, "collection_close", nil) })
	with := func(m map[string]any) map[string]any {
		m["dir"], m["embedder"], m["collection"] = home, "keyword", "c"
		return m
	}
	if r := raw(t, "collection_index", with(map[string]any{"path": filepath.Join(home, "nope")})); r["ok"] == true {
		t.Fatal("a path that does not exist: want an error")
	}
	if _, err := os.Stat(filepath.Join(home, "c.zdb")); err == nil {
		t.Error("the failed call created the collection")
	}
	if got := do(t, "collection_index", with(map[string]any{"documents": []any{}})); got["added"] != 0.0 {
		t.Errorf("an empty list of documents: %v", got)
	}
}
