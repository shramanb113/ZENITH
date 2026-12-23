package capi_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/capi"
)

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
}

func call(t *testing.T, method, args string) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal([]byte(capi.Call(method, args)), &e); err != nil {
		t.Fatalf("%s: reply is not JSON: %v", method, err)
	}
	return e
}

// The whole C surface is one function: a method name and a JSON object in, a
// JSON envelope out. A new feature is a new method, never a new symbol.
func TestCall_DrivesTheLibraryWithOnlyJSON(t *testing.T) {
	e := call(t, "open", `{"path":":memory:","options":{"bm25_only":true}}`)
	if !e.OK {
		t.Fatal(e.Error)
	}
	var h struct{ Handle int64 }
	json.Unmarshal(e.Result, &h)

	if e := call(t, "add", `{"handle":`+itoa(h.Handle)+`,"id":"a","text":"kubernetes guide","attrs":{"k":"v"}}`); !e.OK {
		t.Fatal(e.Error)
	}
	e = call(t, "search", `{"handle":`+itoa(h.Handle)+`,"query":"kubernetes"}`)
	var hits []map[string]any
	json.Unmarshal(e.Result, &hits)
	if !e.OK || len(hits) != 1 || hits[0]["id"] != "a" {
		t.Fatalf("search = %+v", e)
	}
	if e := call(t, "close", `{"handle":`+itoa(h.Handle)+`}`); !e.OK {
		t.Fatal(e.Error)
	}
}

func TestCall_FailuresComeBackAsErrorsNeverCrashes(t *testing.T) {
	for name, c := range map[string][2]string{
		"unknown method": {"nope", `{}`},
		"bad json":       {"add", `{`},
		"bad handle":     {"count", `{"handle":9999}`},
	} {
		if e := call(t, c[0], c[1]); e.OK || e.Error == "" {
			t.Errorf("%s: got %+v, want an error", name, e)
		}
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestCall_RetrieveHonoursMinRelevance(t *testing.T) {
	h := open(t)
	capi.Add(h, "refunds", "Refund policy: customers may return items within thirty days for a full refund.", "")
	capi.Add(h, "pg", "PostgreSQL is a relational database with strong transaction guarantees.", "")
	call := func(opts string) string {
		return capi.Call("retrieve", fmt.Sprintf(`{"handle":%d,"query":"refund window","options":%s}`, h, opts))
	}
	// "refund window" half-matches the policy (relevance about 0.4).
	if r := call(`{"max_tokens":200}`); !strings.Contains(r, `"id":"refunds"`) {
		t.Fatalf("default keeps the half match: %s", r)
	}
	if r := call(`{"max_tokens":200,"min_relevance":0.9}`); strings.Contains(r, `"id":"refunds"`) {
		t.Fatalf("a 0.9 bar must drop it: %s", r)
	}
	if r := call(`{"max_tokens":200,"min_relevance":-1}`); !strings.Contains(r, `"id":"refunds"`) {
		t.Fatalf("-1 keeps everything: %s", r)
	}
}

func TestCall_RetrieveHonoursMaxPerSource(t *testing.T) {
	h := open(t)
	capi.Add(h, "long#c0", "needle alpha bravo", `{"source":"long"}`)
	capi.Add(h, "long#c1", "needle delta echo", `{"source":"long"}`)
	call := func(opts string) int {
		r := capi.Call("retrieve", fmt.Sprintf(`{"handle":%d,"query":"needle","options":%s}`, h, opts))
		return strings.Count(r, `"id":"long#c`)
	}
	if n := call(`{"min_relevance":-1}`); n != 1 {
		t.Fatalf("omitted: %d passages, want 1", n)
	}
	if n := call(`{"min_relevance":-1,"max_per_source":-1}`); n != 2 {
		t.Fatalf("max_per_source -1: %d passages, want 2", n)
	}
	if n := call(`{"min_relevance":-1,"max_per_source":1}`); n != 1 {
		t.Fatalf("max_per_source 1: %d passages", n)
	}
}

func TestCall_AddManyStoresEveryDocumentAtomically(t *testing.T) {
	h := open(t)
	r := capi.Call("add_many", fmt.Sprintf(`{"handle":%d,"docs":[
		{"id":"a","text":"alpha beta","attrs":{"n":1}},
		{"id":"b","text":"gamma delta"}]}`, h))
	if !strings.Contains(r, `"ok":true`) {
		t.Fatal(r)
	}
	if n, _ := capi.Count(h); n != 2 {
		t.Fatalf("count = %d", n)
	}
	got, err := capi.Get(h, "a")
	if err != nil || !strings.Contains(got, `"n":1`) {
		t.Fatalf("attrs lost: %s %v", got, err)
	}
	// One bad document rejects the whole call; nothing is stored.
	r = capi.Call("add_many", fmt.Sprintf(`{"handle":%d,"docs":[{"id":"c","text":"fine"},{"id":"","text":"no id"}]}`, h))
	if strings.Contains(r, `"ok":true`) {
		t.Fatalf("empty id must fail: %s", r)
	}
	if n, _ := capi.Count(h); n != 2 {
		t.Fatalf("a failed batch must store nothing, count = %d", n)
	}
}

func TestCall_MalformedFilterIsAnInvalidArgument(t *testing.T) {
	h := open(t)
	capi.Add(h, "a", "alpha", "")
	for _, f := range []string{`{"op":"bogus"}`, `{"op":"eq"}`} {
		r := capi.Call("search", fmt.Sprintf(`{"handle":%d,"query":"alpha","options":{"filter":%s}}`, h, f))
		if !strings.Contains(r, `"code":"invalid_argument"`) {
			t.Fatalf("filter %s should be invalid_argument, got %s", f, r)
		}
	}
}

func TestCall_AddManyCountsDistinctDocuments(t *testing.T) {
	h := open(t)
	r := capi.Call("add_many", fmt.Sprintf(`{"handle":%d,"docs":[{"id":"a","text":"x one"},{"id":"a","text":"x two"}]}`, h))
	if !strings.Contains(r, `"result":1`) {
		t.Fatalf("two documents with one id are one document: %s", r)
	}
}

func TestCall_OpenRefusesAnEmptyPath(t *testing.T) {
	r := capi.Call("open", `{"path":""}`)
	if !strings.Contains(r, `"code":"invalid_argument"`) {
		t.Fatalf("an empty path must be refused, got %s", r)
	}
}

func TestCall_SearchHonoursTheOpenLimitWhenNoneIsGiven(t *testing.T) {
	h, err := capi.Open(":memory:", `{"bm25_only":true,"limit":2}`)
	if err != nil {
		t.Fatal(err)
	}
	defer capi.Close(h)
	for i := 0; i < 5; i++ {
		capi.Add(h, fmt.Sprintf("d%d", i), "shared word", "")
	}
	r := capi.Call("search", fmt.Sprintf(`{"handle":%d,"query":"shared"}`, h))
	if strings.Count(r, `"id":`) != 2 {
		t.Fatalf("limit 2 from open should apply: %s", r)
	}
}

func TestCall_AddFileIndexesAPdfAndRefusesBadFiles(t *testing.T) {
	e := call(t, "open", `{"path":":memory:","options":{"bm25_only":true}}`)
	var h struct{ Handle int64 }
	json.Unmarshal(e.Result, &h)
	hs := itoa(h.Handle)
	pdf := strings.ReplaceAll(filepath.Join("..", "ingest", "pdf", "testdata", "multipage.pdf"), `\`, `/`)

	e = call(t, "add_file", `{"handle":`+hs+`,"path":"`+pdf+`","id":"manual","attrs":{"team":"docs"}}`)
	if !e.OK {
		t.Fatal(e.Error)
	}
	var n int
	json.Unmarshal(e.Result, &n)
	if n < 2 {
		t.Fatalf("add_file stored %d passages, want several", n)
	}
	if e := call(t, "count", `{"handle":`+hs+`}`); string(e.Result) != itoa(int64(n)) {
		t.Fatalf("count = %s, want %d", e.Result, n)
	}

	for name, args := range map[string]string{
		"missing file": `{"handle":` + hs + `,"path":"/no/such/file.pdf"}`,
		"empty path":   `{"handle":` + hs + `,"path":""}`,
	} {
		if e := call(t, "add_file", args); e.OK {
			t.Fatalf("%s: want an error", name)
		}
	}
}
