package capi_test

import (
	"encoding/json"
	"log/slog"
	"testing"

	"context"

	"github.com/shramanb113/ZENITH/internal/capi"
)

// A library embedded in someone else's process must not write to their
// stderr. Logging is off unless asked for.
func TestQuietLogs_SilencesTheDefaultLogger(t *testing.T) {
	prev := slog.Default()
	defer slog.SetDefault(prev)
	slog.SetDefault(slog.New(slog.NewTextHandler(discardWriter{}, nil)))

	capi.QuietLogs("")
	if slog.Default().Enabled(context.Background(), slog.LevelError) {
		t.Fatal("errors are still logged by default")
	}
	capi.QuietLogs("debug")
	if !slog.Default().Enabled(context.Background(), slog.LevelDebug) {
		t.Fatal("ZENITH_LOG=debug must turn logging back on")
	}
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }

// Errors carry a stable code so each language can raise a specific exception
// instead of parsing messages.
func TestCall_ErrorsCarryAStableCode(t *testing.T) {
	type rep struct {
		OK    bool   `json:"ok"`
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	get := func(method, args string) rep {
		var r rep
		json.Unmarshal([]byte(capi.Call(method, args)), &r)
		return r
	}
	var h struct {
		Result struct{ Handle int64 } `json:"result"`
	}
	json.Unmarshal([]byte(capi.Call("open", `{"path":":memory:","options":{"bm25_only":true}}`)), &h)
	hs := itoa(h.Result.Handle)

	cases := map[string]struct{ method, args, code string }{
		"unknown handle": {"count", `{"handle":987654}`, "closed"},
		"empty id":       {"add", `{"handle":` + hs + `,"id":"","text":"x"}`, "invalid_argument"},
		"empty text":     {"add", `{"handle":` + hs + `,"id":"a","text":""}`, "invalid_argument"},
		"id with ||":     {"add", `{"handle":` + hs + `,"id":"a||b","text":"x"}`, "invalid_argument"},
		"bad json":       {"add", `{`, "invalid_argument"},
		"unknown method": {"frobnicate", `{}`, "invalid_argument"},
		"missing doc":    {"get", `{"handle":` + hs + `,"id":"nope"}`, "not_found"},
	}
	for name, c := range cases {
		r := get(c.method, c.args)
		if r.OK || r.Code != c.code {
			t.Errorf("%s: got ok=%v code=%q (%s), want code %q", name, r.OK, r.Code, r.Error, c.code)
		}
	}
}

func TestCall_OpeningTheSameIndexTwiceIsALockedError(t *testing.T) {
	dir := t.TempDir()
	args := `{"path":` + quote(dir+"/x.zdb") + `,"options":{"bm25_only":true}}`
	first := capi.Call("open", args)
	if !contains(first, `"ok":true`) {
		t.Fatal(first)
	}
	var h struct {
		Result struct{ Handle int64 } `json:"result"`
	}
	json.Unmarshal([]byte(first), &h)
	defer capi.Call("close", `{"handle":`+itoa(h.Result.Handle)+`}`)

	var r struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	json.Unmarshal([]byte(capi.Call("open", args)), &r)
	if r.OK || r.Code != "locked" {
		t.Fatalf("second open: ok=%v code=%q, want locked", r.OK, r.Code)
	}
}

func TestCall_VersionHandshake(t *testing.T) {
	var r struct {
		OK     bool `json:"ok"`
		Result struct {
			ABI     int    `json:"abi"`
			Version string `json:"version"`
		} `json:"result"`
	}
	json.Unmarshal([]byte(capi.Call("version", `{}`)), &r)
	if !r.OK || r.Result.ABI != capi.ABIVersion || r.Result.Version == "" {
		t.Fatalf("version reply = %+v", r)
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }
func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// A misspelt option must fail loudly; silently ignoring "bm25only" would give
// the caller a different engine than they asked for.
func TestCall_UnknownOptionsAreRejected(t *testing.T) {
	for name, args := range map[string]string{
		"open option":     `{"path":":memory:","options":{"bm25only":true}}`,
		"top-level field": `{"path":":memory:","pth":"x"}`,
	} {
		var r struct {
			OK   bool   `json:"ok"`
			Code string `json:"code"`
		}
		json.Unmarshal([]byte(capi.Call("open", args)), &r)
		if r.OK || r.Code != "invalid_argument" {
			t.Errorf("%s: ok=%v code=%q, want invalid_argument", name, r.OK, r.Code)
		}
	}
	h := openHandle(t)
	var r struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	json.Unmarshal([]byte(capi.Call("search", `{"handle":`+itoa(h)+`,"query":"x","options":{"limt":3}}`)), &r)
	if r.OK || r.Code != "invalid_argument" {
		t.Errorf("search option typo: ok=%v code=%q", r.OK, r.Code)
	}
}

func openHandle(t *testing.T) int64 {
	t.Helper()
	var h struct {
		Result struct{ Handle int64 } `json:"result"`
	}
	json.Unmarshal([]byte(capi.Call("open", `{"path":":memory:","options":{"bm25_only":true}}`)), &h)
	t.Cleanup(func() { capi.Call("close", `{"handle":`+itoa(h.Result.Handle)+`}`) })
	return h.Result.Handle
}
