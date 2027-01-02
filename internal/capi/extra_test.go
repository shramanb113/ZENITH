package capi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// call runs method and returns its result, failing the test on an error reply.
func call(t *testing.T, method string, args map[string]any) any {
	t.Helper()
	ok, result, msg := try(t, method, args)
	if !ok {
		t.Fatalf("%s: %s", method, msg)
	}
	return result
}

func try(t *testing.T, method string, args map[string]any) (bool, any, string) {
	t.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		OK     bool   `json:"ok"`
		Result any    `json:"result"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal([]byte(Call(method, string(b))), &reply); err != nil {
		t.Fatal(err)
	}
	return reply.OK, reply.Result, reply.Error
}

type m = map[string]any

func asJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestExtraCalls(t *testing.T) {
	h := call(t, "open", m{"path": ":memory:", "options": m{"bm25_only": true, "fuzzy_distance": 1, "cache_size": 10,
		"chunking": m{"max_tokens": 100}, "without_word_vectors": true, "query_cache": m{"size": 8, "ttl": 60}}}).(m)["handle"]
	defer call(t, "close", m{"handle": h})
	for id, team := range map[string]string{"a": "x", "b": "y", "c": "x"} {
		call(t, "add", m{"handle": h, "id": id, "text": "raft elects a leader " + id, "attrs": m{"team": team}})
	}
	want := func(method string, args m, substrings ...string) any {
		t.Helper()
		args["handle"] = h
		got := call(t, method, args)
		for _, s := range substrings {
			if !strings.Contains(asJSON(got), s) {
				t.Errorf("%s: %s lacks %s", method, asJSON(got), s)
			}
		}
		return got
	}
	want("ids", m{}, `["a","b","c"]`)
	want("facets", m{"fields": []string{"team"}}, `"team":[{"count":2,"value":"x"},{"count":1,"value":"y"}]`)
	want("search_facets", m{"query": "leader", "fields": []string{"team"}, "options": m{"limit": 1}}, `"facets"`, `"count":2`)
	want("suggest", m{"prefix": "lea"}, `"leader"`)
	want("search", m{"query": "leader", "options": m{"explain": true, "vector_weight": 2, "ident_boost": 1,
		"fuse_by_document": "sum", "group_files": true}}, `"signals"`, `"query_terms"`)
	all := want("search", m{"query": "leader"}).([]any)
	page := want("search", m{"query": "leader", "options": m{"offset": 1, "limit": 1}}).([]any)
	if len(page) != 1 || page[0].(m)["id"] != all[1].(m)["id"] {
		t.Errorf("offset: %s of %s", asJSON(page), asJSON(all))
	}
	want("retrieve", m{"query": "leader", "options": m{"max_passages": 1, "candidates": 5, "tail_words": -1,
		"file_terms": 0.5, "passage_words": -1, "sentence_trim": -1}}, `"citations":[{`)
	want("read", m{"id": "a"}, `raft elects`, `"start_line":1`)
	want("status", m{}, `"count":3`, `"semantic":false`)
	want("passages", m{"id": "a"}, `1`)
	want("indexed_root", m{"id": "a"}, `""`)
	want("remove_many", m{"ids": []string{"a", "b"}})
	want("ids", m{}, `["c"]`)
	want("remove_prefix", m{"prefix": "c"}, `1`)
	for method, args := range map[string]m{
		"remove_prefix": {"prefix": ""},
		"read":          {"id": "gone"},
		"add_url":       {"path": "."},
		"add_dir":       {"path": "extra_test.go"},
		"search":        {"query": "x", "options": m{"fuse_by_document": "max"}},
	} {
		args["handle"] = h
		if ok, _, _ := try(t, method, args); ok {
			t.Errorf("%s %v was accepted", method, args)
		}
	}
}

func TestFoldersAndMaintenance(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("zebra crossing"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "i.db")
	h := call(t, "open", m{"path": path, "options": m{"bm25_only": true}}).(m)["handle"]
	if got := call(t, "add_dir", m{"handle": h, "path": dir}); got.(m)["added"] != 1.0 {
		t.Fatal(asJSON(got))
	}
	if n := call(t, "add_file", m{"handle": h, "path": filepath.Join(dir, "a.md"), "id": "f", "options": m{"source": "notes"}}); n != 1.0 {
		t.Fatal(asJSON(n))
	}
	call(t, "close", m{"handle": h})
	call(t, "compact", m{"path": path})
	ro := call(t, "open", m{"path": path, "options": m{"bm25_only": true, "read_only": true}}).(m)["handle"]
	defer call(t, "close", m{"handle": ro})
	if ok, _, _ := try(t, "add", m{"handle": ro, "id": "x", "text": "y"}); ok {
		t.Error("a read-only index took a write")
	}
	if ok, _, _ := try(t, "migrate", m{"path": filepath.Join(dir, "a.md")}); ok {
		t.Error("migrate accepted a text file")
	}
}

func TestModels(t *testing.T) {
	list := asJSON(call(t, "models", m{"options": m{"dir": t.TempDir()}}))
	for _, want := range []string{`"gte-small"`, `"reranker"`} {
		if !strings.Contains(list, want) {
			t.Errorf("models lacks %s: %s", want, list)
		}
	}
	if ok, _, _ := try(t, "pull_model", m{"id": "no-such-model", "options": m{"dir": t.TempDir()}}); ok {
		t.Error("an unknown model was pulled")
	}
}

func TestCollectionStatusAndUI(t *testing.T) {
	dir := t.TempDir()
	call(t, "collection_index", m{"options": m{"collection": "Notes.v1", "dir": dir, "embedder": "keyword",
		"documents": []m{{"id": "a", "text": "raft elects a leader"}}}})
	defer call(t, "collection_close", m{})
	st := asJSON(call(t, "collection_status", m{"options": m{"collection": "Notes.v1", "dir": dir, "embedder": "keyword"}}))
	if !strings.Contains(st, `"ids":["a"]`) || !strings.Contains(st, `"count":1`) {
		t.Error(st)
	}
	ui := call(t, "ui_start", m{"options": m{"dir": dir, "embedder": "keyword"}}).(m)
	url := ui["url"].(string)
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatal(url)
	}
	jar, _ := cookiejar.New(nil)
	res, err := (&http.Client{Jar: jar}).Get(url + "&c=Notes.v1&q=leader")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), "Notes.v1") || !strings.Contains(string(page), "elects") {
		t.Fatalf("%d %s", res.StatusCode, page)
	}
	if got := call(t, "ui_stop", m{"options": m{"handle": ui["handle"]}}); got != true {
		t.Error("not stopped")
	}
	if _, err := http.Get(url); err == nil {
		t.Error("still serving after ui_stop")
	}
}
