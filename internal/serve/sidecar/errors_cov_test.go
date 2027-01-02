package sidecar

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Every error the store can return has one status and code on the wire, in the
// native shape and in Chroma's, and an unknown one never leaks its text.
func TestStoreErrorsOnTheWire(t *testing.T) {
	s, _, _, _ := newTest(t, nil)
	for _, c := range []struct {
		err    error
		status int
		code   string
		chroma int
	}{
		{collections.ErrInvalidID, 400, "invalid_id", 400},
		{collections.ErrNotFound, 404, "not_found", 404},
		{collections.ErrDocNotFound, 404, "doc_not_found", 404},
		{collections.ErrExists, 409, "exists", 409},
		{zenith.ErrEmbedding, 502, "embedding_failed", 502},
		{zenith.ErrCorrupt, 500, "corrupt", 500},
		{zenith.ErrEmbedderMismatch, 409, "embedder_mismatch", 500},
		{zenith.ErrIncompatibleVersion, 409, "incompatible_format", 500},
		{collections.ErrQuota, 403, "quota_exceeded", 403},
		{collections.ErrTooManyCollections, 403, "collection_limit", 403},
		{collections.ErrShuttingDown, 503, "unavailable", 503},
		{zenith.ErrLocked, 503, "unavailable", 503},
		{zenith.ErrClosed, 503, "unavailable", 503},
		{errors.New("open /srv/secret/path: boom"), 500, "internal", 500},
	} {
		wrapped := fmt.Errorf("op: %w", c.err)
		rec := httptest.NewRecorder()
		s.colErr(rec, wrapped)
		var body struct{ Code, Error string }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if rec.Code != c.status || body.Code != c.code {
			t.Errorf("%v: %d %q, want %d %q", c.err, rec.Code, body.Code, c.status, c.code)
		}
		ch := httptest.NewRecorder()
		s.chromaErr(ch, wrapped)
		if ch.Code != c.chroma {
			t.Errorf("chroma %v: %d, want %d", c.err, ch.Code, c.chroma)
		}
		for _, out := range []string{rec.Body.String(), ch.Body.String()} {
			if strings.Contains(out, "/srv/secret") {
				t.Errorf("a server path reached the client: %s", out)
			}
		}
	}
}

func TestChromaCollectionPagingAndCounts(t *testing.T) {
	ts := newChromaTest(t, nil)
	const base = "/api/v2/tenants/default_tenant/databases/default_database"
	for _, name := range []string{"a", "b", "c"} {
		if r, body := doAny(t, ts, "POST", base+"/collections", map[string]any{"name": name}, nil); r.StatusCode >= 300 {
			t.Fatal(r.StatusCode, body)
		}
	}
	for query, want := range map[string]int{"": 3, "?limit=2": 2, "?offset=2": 1, "?offset=9": 0, "?limit=-1&offset=x": 3} {
		r, body := doAny(t, ts, "GET", base+"/collections"+query, nil, nil)
		list, ok := body.([]any)
		if r.StatusCode != 200 || !ok || len(list) != want {
			t.Errorf("list%s: %d %v", query, r.StatusCode, body)
		}
	}
	if r, n := doAny(t, ts, "GET", base+"/collections_count", nil, nil); r.StatusCode != 200 || n != 3.0 {
		t.Errorf("count = %v", n)
	}
	const v1 = "/api/v1/collections"
	for _, c := range []struct{ method, path string }{
		{"DELETE", v1 + "/nope"}, {"GET", v1 + "/nope/count"}, {"GET", v1 + "/nope"},
	} {
		if r, body := doAny(t, ts, c.method, c.path, nil, nil); r.StatusCode != 404 {
			t.Errorf("%s %s: %d %v", c.method, c.path, r.StatusCode, body)
		}
	}
	for name, req := range map[string]map[string]any{
		"no ids":           {},
		"no documents":     {"ids": []string{"1"}},
		"short documents":  {"ids": []string{"1", "2"}, "documents": []string{"x"}},
		"short metadatas":  {"ids": []string{"1", "2"}, "documents": []string{"x", "y"}, "metadatas": []any{nil}},
		"short embeddings": {"ids": []string{"1", "2"}, "documents": []string{"x", "y"}, "embeddings": [][]float32{{1}}},
		"empty id":         {"ids": []string{""}, "documents": []string{"x"}},
		"blank document":   {"ids": []string{"1"}, "documents": []string{"  "}},
	} {
		if r, body := doAny(t, ts, "POST", v1+"/a/add", req, nil); r.StatusCode != 400 {
			t.Errorf("%s: %d %v", name, r.StatusCode, body)
		}
	}
	if r, n := doAny(t, ts, "GET", v1+"/a/count", nil, nil); r.StatusCode != 200 || n != 0.0 {
		t.Errorf("a refused add stored something: %v", n)
	}
}
