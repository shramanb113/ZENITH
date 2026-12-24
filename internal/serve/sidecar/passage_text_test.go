package sidecar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
)

func newColServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	m, err := collections.New(collections.Config{Root: t.TempDir(), Embedder: keyed{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.CloseAll() })
	cfg.Collections = m
	return New(cfg)
}

func call(t *testing.T, s *Server, method, path, body string, out any) int {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Zenith-Key", s.cfg.Key)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %d %s: %v", method, path, w.Code, w.Body, err)
		}
	}
	return w.Code
}

// Hits and citations carry the passage itself: for a long document, the part
// that matched and not the whole of it.
func TestResultsCarryPassageText(t *testing.T) {
	s := newColServer(t, Config{Key: "k"})
	var b strings.Builder
	for i := range 300 {
		fmt.Fprintf(&b, "Paragraph %d talks about ordinary warehouse matters and shelving.\n\n", i)
		if i == 200 {
			b.WriteString("The quokka refund window is thirty days.\n\n")
		}
	}
	long := b.String()
	docs, _ := json.Marshal(map[string]any{"docs": []map[string]any{{"id": "long", "text": long}, {"id": "short", "text": "Quokka food [2] is eucalyptus."}}})
	call(t, s, "POST", "/v1/collections", `{"id":"c"}`, nil)
	if code := call(t, s, "PUT", "/v1/collections/c/docs", string(docs), nil); code != 200 {
		t.Fatal(code)
	}

	var res struct{ Results map[string]queryOut }
	call(t, s, "POST", "/v1/collections/c/search", `{"queries":[{"id":"q","text":"quokka refund window"}]}`, &res)
	hits := res.Results["q"].Hits
	if len(hits) == 0 || hits[0].ID != "long" {
		t.Fatalf("hits: %+v", hits)
	}
	if got := hits[0].Text; !strings.Contains(got, "quokka refund window") || len(got) >= len(long) || !strings.Contains(long, got) {
		t.Errorf("hit text is not the matching passage (%d of %d bytes): %.100q", len(got), len(long), got)
	}

	var ret struct {
		Context   string
		Citations []map[string]any
	}
	call(t, s, "POST", "/v1/collections/c/retrieve", `{"query":"quokka refund window","min_relevance":-1}`, &ret)
	if len(ret.Citations) == 0 {
		t.Fatal("no citations")
	}
	for _, c := range ret.Citations {
		text, _ := c["text"].(string)
		if text == "" || !strings.Contains(ret.Context, fmt.Sprintf("[%v] %s", c["n"], text)) {
			t.Errorf("citation %v: text %.80q is not its passage in the context", c["n"], text)
		}
		for _, k := range []string{"relevance", "start_line", "end_line", "page"} {
			if _, ok := c[k]; !ok {
				t.Errorf("citation %v has no %q", c["n"], k)
			}
		}
		if c["source"] == "long" && c["start_line"] == nil {
			t.Errorf("a passage of a long document has no line: %v", c)
		}
	}
}

// keyed is windowed with one meaning: whether a text is about quokkas.
type keyed struct{ windowed }

func (keyed) Embed(_ context.Context, s string) ([]float32, error) {
	if strings.Contains(strings.ToLower(s), "quokka") {
		return []float32{1, 0, 0, 0}, nil
	}
	return []float32{0, 1, 0, 0}, nil
}

func (k keyed) EmbedBatch(ctx context.Context, ts []string) ([][]float32, error) {
	out := make([][]float32, len(ts))
	for i, s := range ts {
		out[i], _ = k.Embed(ctx, s)
	}
	return out, nil
}
