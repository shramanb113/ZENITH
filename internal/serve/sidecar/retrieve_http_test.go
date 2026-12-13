package sidecar

import "testing"

// POST /v1/collections/{id}/retrieve answers with prompt-ready context: the
// passage text, numbered, with the citations that point back to documents.
func TestCollections_RetrieveReturnsCitedContext(t *testing.T) {
	_, ts, _, _ := newColTest(t, func(c *Config) { c.Key = "admin-key" })
	admin := map[string]string{"X-Zenith-Key": "admin-key"}
	if resp, body := do(t, ts, "POST", "/v1/collections", map[string]any{"id": "kb"}, admin); resp.StatusCode != 201 {
		t.Fatalf("create: %d %v", resp.StatusCode, body)
	}
	put := map[string]any{"docs": []map[string]any{
		{"id": "go", "text": "Go channels let goroutines communicate safely without locks"},
		{"id": "cook", "text": "Slow roasting tomatoes concentrates their sweetness"},
	}}
	if resp, body := do(t, ts, "PUT", "/v1/collections/kb/docs", put, admin); resp.StatusCode != 200 {
		t.Fatalf("put: %d %v", resp.StatusCode, body)
	}

	resp, body := do(t, ts, "POST", "/v1/collections/kb/retrieve",
		map[string]any{"query": "goroutines channels", "max_tokens": 200}, admin)
	if resp.StatusCode != 200 {
		t.Fatalf("retrieve: %d %v", resp.StatusCode, body)
	}
	text, _ := body["context"].(string)
	if text == "" || text[:3] != "[1]" {
		t.Fatalf("context = %q, want numbered passage text", text)
	}
	cites, _ := body["citations"].([]any)
	if len(cites) == 0 {
		t.Fatalf("no citations in %v", body)
	}
	first, _ := cites[0].(map[string]any)
	if first["id"] != "go" || first["n"] != float64(1) {
		t.Fatalf("first citation = %v, want n=1 id=go", first)
	}
}

func TestCollections_RetrieveNeedsAQuery(t *testing.T) {
	_, ts, _, _ := newColTest(t, func(c *Config) { c.Key = "admin-key" })
	admin := map[string]string{"X-Zenith-Key": "admin-key"}
	do(t, ts, "POST", "/v1/collections", map[string]any{"id": "kb"}, admin)
	resp, _ := do(t, ts, "POST", "/v1/collections/kb/retrieve", map[string]any{"query": "  "}, admin)
	if resp.StatusCode != 400 {
		t.Fatalf("want 400, got %d", resp.StatusCode)
	}
}
