package capi_test

import (
	"encoding/json"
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
