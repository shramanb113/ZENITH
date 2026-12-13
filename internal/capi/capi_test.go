package capi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/capi"
)

type hit struct {
	ID    string         `json:"id"`
	Score float64        `json:"score"`
	Text  string         `json:"text"`
	Attrs map[string]any `json:"attrs"`
}

func open(t *testing.T) int64 {
	t.Helper()
	h, err := capi.Open(":memory:", `{"bm25_only":true}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { capi.Close(h) })
	return h
}

// Whatever language drives the library goes through these calls with only
// strings and numbers: add a document, search it, read it back, delete it.
func TestRoundTrip_AddSearchGetDelete(t *testing.T) {
	h := open(t)
	if err := capi.Add(h, "a", "kubernetes operators guide", `{"lang":"en","year":2024}`); err != nil {
		t.Fatal(err)
	}
	if err := capi.Add(h, "b", "cooking with tomatoes", ""); err != nil {
		t.Fatal(err)
	}
	if n, _ := capi.Count(h); n != 2 {
		t.Fatalf("count = %d", n)
	}

	out, err := capi.Search(h, "kubernetes", `{"limit":5}`)
	if err != nil {
		t.Fatal(err)
	}
	var hits []hit
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatalf("search output %q: %v", out, err)
	}
	if len(hits) != 1 || hits[0].ID != "a" || hits[0].Text != "kubernetes operators guide" || hits[0].Attrs["lang"] != "en" {
		t.Fatalf("hits = %+v", hits)
	}

	got, err := capi.Get(h, "a")
	if err != nil || !strings.Contains(got, "kubernetes operators guide") {
		t.Fatalf("get = %q, %v", got, err)
	}
	if err := capi.Delete(h, "a"); err != nil {
		t.Fatal(err)
	}
	if out, _ := capi.Search(h, "kubernetes", ""); out != "[]" {
		t.Fatalf("after delete search = %q, want []", out)
	}
}

func TestSearch_FilterFromJSON(t *testing.T) {
	h := open(t)
	capi.Add(h, "en", "kubernetes guide", `{"lang":"en"}`)
	capi.Add(h, "fr", "kubernetes guide", `{"lang":"fr"}`)
	out, err := capi.Search(h, "kubernetes", `{"filter":{"op":"eq","field":"lang","value":"fr"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var hits []hit
	json.Unmarshal([]byte(out), &hits)
	if len(hits) != 1 || hits[0].ID != "fr" {
		t.Fatalf("hits = %+v", hits)
	}
}

func TestRetrieve_ReturnsCitedContext(t *testing.T) {
	h := open(t)
	capi.Add(h, "go", "Go channels let goroutines communicate safely", "")
	out, err := capi.Retrieve(h, "goroutines channels", `{"max_tokens":200}`)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Context   string `json:"context"`
		Citations []struct {
			N  int    `json:"n"`
			ID string `json:"id"`
		} `json:"citations"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(r.Context, "[1] Go channels") || len(r.Citations) != 1 || r.Citations[0].ID != "go" {
		t.Fatalf("retrieve = %+v", r)
	}
}

func TestErrors_AreReturnedNotPanicked(t *testing.T) {
	if _, err := capi.Search(424242, "x", ""); err == nil {
		t.Error("an unknown handle must be an error")
	}
	h := open(t)
	if err := capi.Add(h, "", "text", ""); err == nil {
		t.Error("an empty id must be an error")
	}
	if err := capi.Add(h, "x", "text", "not json"); err == nil {
		t.Error("malformed attrs must be an error")
	}
	if _, err := capi.Open(":memory:", "{bad"); err == nil {
		t.Error("malformed options must be an error")
	}
	if err := capi.Close(h); err != nil {
		t.Error(err)
	}
	if err := capi.Close(h); err == nil {
		t.Error("closing twice must be an error, not a crash")
	}
}

func TestSemantic_ReportsMode(t *testing.T) {
	h := open(t)
	if s, _ := capi.Semantic(h); s {
		t.Error("bm25-only reported semantic")
	}
}

// Callers in every language get the same absolute confidence and the same
// floor as Go callers.
func TestSearch_ReportsRelevanceAndHonoursAFloor(t *testing.T) {
	h := open(t)
	capi.Add(h, "k8s", "Kubernetes orchestrates containers across a cluster", "")
	capi.Add(h, "tomato", "Slow roasting tomatoes concentrates their sweetness", "")
	out, err := capi.Search(h, "kubernetes cluster", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var hits []struct {
		ID        string  `json:"id"`
		Relevance float64 `json:"relevance"`
	}
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].ID != "k8s" || hits[0].Relevance < 0.5 {
		t.Fatalf("hits = %+v", hits)
	}
	out, err = capi.Search(h, "kubernetes cluster", `{"min_relevance":0.5}`)
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal([]byte(out), &hits)
	if len(hits) != 1 || hits[0].ID != "k8s" {
		t.Fatalf("with a floor: %+v", hits)
	}
	if _, err := capi.Search(h, "x", `{"min_relevance":2}`); err == nil {
		t.Fatal("a floor above 1 must be an error")
	}
}
