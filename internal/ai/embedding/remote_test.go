package embedding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testKey = "sk-test-SECRET-0001"

type recorded struct {
	Path, Auth, Model string
	Input             []string
}

// fakeProvider speaks both the OpenAI and the Ollama batch shapes. Vector i of
// a request is {len(text), i+1}, and OpenAI data is returned in reverse order.
type fakeProvider struct {
	mu   sync.Mutex
	got  []recorded
	dims int
	// fail, when it returns true, has already written the response.
	fail func(n int, w http.ResponseWriter) bool
}

func (f *fakeProvider) requests() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.got...)
}

func (f *fakeProvider) start(t *testing.T) string {
	t.Helper()
	if f.dims == 0 {
		f.dims = 2
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.got = append(f.got, recorded{r.URL.Path, r.Header.Get("Authorization"), req.Model, req.Input})
		n := len(f.got)
		dims := f.dims
		f.mu.Unlock()
		if f.fail != nil && f.fail(n, w) {
			return
		}
		vec := func(i int) []float32 {
			v := make([]float32, dims)
			v[0], v[1] = float32(len(req.Input[i])), float32(i+1)
			return v
		}
		if r.URL.Path == "/api/embed" {
			var out [][]float32
			for i := range req.Input {
				out = append(out, vec(i))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
			return
		}
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		var data []item
		for i := len(req.Input) - 1; i >= 0; i-- {
			data = append(data, item{i, vec(i)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func newAPI(t *testing.T, cfg RemoteConfig) *Remote {
	t.Helper()
	r, err := NewOpenAI(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.sleep = func(context.Context, time.Duration) error { return nil }
	return r
}

func TestOpenAIBatchesAndRestoresOrder(t *testing.T) {
	f := &fakeProvider{}
	url := f.start(t)
	r := newAPI(t, RemoteConfig{URL: url + "/v1/", Model: "m", APIKey: testKey, BatchSize: 2})
	texts := []string{"a", "bb", "ccc", "dddd", "eeeee"}
	vecs, err := r.EmbedBatch(context.Background(), texts)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range vecs {
		if int(v[0]) != len(texts[i]) {
			t.Errorf("vector %d belongs to another text: %v", i, v)
		}
	}
	got := f.requests()
	if len(got) != 3 {
		t.Fatalf("requests = %d, want 3", len(got))
	}
	if got[0].Path != "/v1/embeddings" || got[0].Auth != "Bearer "+testKey || got[0].Model != "m" {
		t.Errorf("request = %+v", got[0])
	}
}

func TestRemoteLimitsRequestSize(t *testing.T) {
	f := &fakeProvider{}
	url := f.start(t)
	r := newAPI(t, RemoteConfig{URL: url, Model: "m"})
	big := strings.Repeat("word ", 30_000) // about 50k estimated tokens
	if _, err := r.EmbedBatch(context.Background(), []string{big, big, big, big}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.requests()); n < 2 {
		t.Errorf("requests = %d, want the batch split by size", n)
	}
}

func TestRemoteRetriesAndHonoursRetryAfter(t *testing.T) {
	f := &fakeProvider{fail: func(n int, w http.ResponseWriter) bool {
		switch n {
		case 1:
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			return false
		}
		return true
	}}
	r := newAPI(t, RemoteConfig{URL: f.start(t), Model: "m"})
	var waits []time.Duration
	r.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	if _, err := r.Embed(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if len(waits) != 2 || waits[0] != 7*time.Second || waits[1] <= 0 {
		t.Errorf("waits = %v, want [7s, backoff]", waits)
	}
}

func TestRemoteRetryIsBounded(t *testing.T) {
	f := &fakeProvider{fail: func(_ int, w http.ResponseWriter) bool {
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}}
	r := newAPI(t, RemoteConfig{URL: f.start(t), Model: "m"})
	_, err := r.Embed(context.Background(), "x")
	if !errors.Is(err, ErrRemote) {
		t.Fatalf("err = %v, want ErrRemote", err)
	}
	if n := len(f.requests()); n != 1+maxRetries {
		t.Errorf("requests = %d, want %d", n, 1+maxRetries)
	}
}

func TestRemoteDoesNotRetryClientErrorsAndRedacts(t *testing.T) {
	const text = "confidential-document-text"
	f := &fakeProvider{fail: func(_ int, w http.ResponseWriter) bool {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"error":{"message":"bad key %s for %s","type":"%s","code":"%s"}}`, testKey, text, testKey, text)
		return true
	}}
	r := newAPI(t, RemoteConfig{URL: f.start(t), Model: "m", APIKey: testKey})
	_, err := r.Embed(context.Background(), text)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v, want HTTP 401", err)
	}
	for _, secret := range []string{testKey, text} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaks %q: %v", secret, err)
		}
	}
	if n := len(f.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
	for _, s := range []string{fmt.Sprint(r), fmt.Sprintf("%+v", r), fmt.Sprintf("%#v", r)} {
		if strings.Contains(s, testKey) {
			t.Errorf("printing the client leaks the key: %s", s)
		}
	}
}

func TestRemoteDoesNotFollowRedirects(t *testing.T) {
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		leaked = len(b) > 0
	}))
	defer other.Close()
	f := &fakeProvider{fail: func(_ int, w http.ResponseWriter) bool {
		w.Header().Set("Location", other.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
		return true
	}}
	r := newAPI(t, RemoteConfig{URL: f.start(t), Model: "m", APIKey: testKey})
	if _, err := r.Embed(context.Background(), "x"); err == nil {
		t.Fatal("redirect accepted")
	}
	if leaked {
		t.Error("document text was re-sent to the redirect target")
	}
}

func TestRemoteContextCancel(t *testing.T) {
	f := &fakeProvider{fail: func(_ int, w http.ResponseWriter) bool {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	}}
	r, err := NewOpenAI(RemoteConfig{URL: f.start(t), Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = r.Embed(ctx, "x")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want deadline exceeded", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("cancellation did not interrupt the backoff")
	}
}

func TestRemoteDimensions(t *testing.T) {
	f := &fakeProvider{dims: 3}
	r := newAPI(t, RemoteConfig{URL: f.start(t), Model: "m"})
	if r.Dimensions() != 0 {
		t.Fatalf("Dimensions before any response = %d", r.Dimensions())
	}
	if _, err := r.Embed(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if r.Dimensions() != 3 {
		t.Fatalf("Dimensions = %d, want 3", r.Dimensions())
	}
	f.mu.Lock()
	f.dims = 4
	f.mu.Unlock()
	if _, err := r.Embed(context.Background(), "y"); err == nil {
		t.Error("a response of another size was accepted")
	}
}

func TestRemoteRejectsMalformedResponses(t *testing.T) {
	for name, body := range map[string]string{
		"too few":         `{"data":[{"index":0,"embedding":[1,2]}]}`,
		"duplicate index": `{"data":[{"index":0,"embedding":[1,2]},{"index":0,"embedding":[1,2]}]}`,
		"out of range":    `{"data":[{"index":0,"embedding":[1,2]},{"index":2,"embedding":[1,2]}]}`,
		"empty vector":    `{"data":[{"index":0,"embedding":[1,2]},{"index":1,"embedding":[]}]}`,
		"not json":        `<html>`,
	} {
		f := &fakeProvider{fail: func(_ int, w http.ResponseWriter) bool { _, _ = io.WriteString(w, body); return true }}
		r := newAPI(t, RemoteConfig{URL: f.start(t), Model: "m"})
		if _, err := r.EmbedBatch(context.Background(), []string{"a", "b"}); !errors.Is(err, ErrRemote) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestRemotePrefixes(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		model      string
		query, doc *string
		wantQ      string
		wantD      string
	}{
		{model: "nomic-embed-text", wantQ: "search_query: ", wantD: "search_document: "},
		{model: "nomic-embed-text:latest", wantQ: "search_query: ", wantD: "search_document: "},
		{model: "intfloat/multilingual-e5-large", wantQ: "query: ", wantD: "passage: "},
		{model: "mxbai-embed-large", wantQ: "Represent this sentence for searching relevant passages: "},
		{model: "text-embedding-3-small"},
		{model: "qwen3-embedding:0.6b", wantQ: "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:"},
		{model: "Qwen/Qwen3-Embedding-8B", wantQ: "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:"},
		{model: "nomic-embed-text", query: str(""), doc: str("")},
		{model: "other", query: str("Q "), doc: str("D "), wantQ: "Q ", wantD: "D "},
	}
	for _, c := range cases {
		f := &fakeProvider{}
		r, err := NewOllama(RemoteConfig{URL: f.start(t), Model: c.model, QueryPrefix: c.query, DocumentPrefix: c.doc})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Embed(context.Background(), "t"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.EmbedQuery(context.Background(), "t"); err != nil {
			t.Fatal(err)
		}
		got := f.requests()
		if got[0].Path != "/api/embed" || got[0].Input[0] != c.wantD+"t" || got[1].Input[0] != c.wantQ+"t" {
			t.Errorf("%s: sent %q and %q", c.model, got[0].Input[0], got[1].Input[0])
		}
	}
}

func TestRemoteIdentity(t *testing.T) {
	str := func(s string) *string { return &s }
	name := func(c RemoteConfig) (string, string) {
		r, err := NewOpenAI(c)
		if err != nil {
			t.Fatal(err)
		}
		return r.Name(), r.CacheIdentity()
	}
	plain, _ := name(RemoteConfig{Model: "text-embedding-3-small"})
	if plain != "api:api.openai.com/text-embedding-3-small" {
		t.Errorf("Name = %q", plain)
	}
	other, _ := name(RemoteConfig{URL: "https://example.com/v1", Model: "text-embedding-3-small"})
	if other == plain {
		t.Error("another provider has the same identity")
	}
	prefixed, pc := name(RemoteConfig{Model: "text-embedding-3-small", DocumentPrefix: str("D ")})
	if prefixed == plain {
		t.Error("another document prefix changes the stored vectors and must change the identity")
	}
	q, qc := name(RemoteConfig{Model: "text-embedding-3-small", DocumentPrefix: str("D "), QueryPrefix: str("Q ")})
	if q != prefixed || qc == pc {
		t.Error("a query prefix changes cached query vectors, not the index")
	}
	at := func(url string) string {
		r, err := NewOllama(RemoteConfig{URL: url, Model: "my-model"})
		if err != nil {
			t.Fatal(err)
		}
		return r.CacheIdentity()
	}
	if at("http://gpu-a:11434") == at("http://gpu-b:11434") {
		t.Error("two Ollama servers must not share cached vectors")
	}
	if at("") != "ollama:my-model|q:" {
		t.Errorf("the local server's identity changed: %q", at(""))
	}
	o, err := NewOllama(RemoteConfig{Model: "my-model"})
	if err != nil || o.Name() != "ollama:my-model" {
		t.Errorf("Name = %q, %v", o.Name(), err)
	}
}

func TestRemoteConfigErrors(t *testing.T) {
	for _, c := range []RemoteConfig{
		{},
		{Model: "m", URL: "ftp://x"},
		{Model: "m", URL: "https://user:" + testKey + "@example.com"},
		{Model: "m", APIKey: "a\nb"},
	} {
		_, err := NewOpenAI(c)
		if err == nil {
			t.Errorf("accepted %+v", c.URL)
		} else if strings.Contains(err.Error(), testKey) {
			t.Errorf("leaks key: %v", err)
		}
	}
}

func TestRemoteRateLimitPausesOtherRequests(t *testing.T) {
	f := &fakeProvider{fail: func(n int, w http.ResponseWriter) bool {
		if n != 1 {
			return false
		}
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	}}
	r := newAPI(t, RemoteConfig{URL: f.start(t), Model: "m"})
	var other []time.Duration // waits of a request made during the pause
	sentBeforeWait := -1
	nested := false
	r.sleep = func(ctx context.Context, d time.Duration) error {
		if nested {
			sentBeforeWait = len(f.requests())
			other = append(other, d)
			return nil
		}
		nested = true
		defer func() { nested = false }()
		_, err := r.EmbedQuery(ctx, "other")
		return err
	}
	if _, err := r.Embed(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if len(other) != 1 || other[0] < 25*time.Second || other[0] > 30*time.Second || sentBeforeWait != 1 {
		t.Errorf("waits = %v after %d requests, want one of about 30s before sending", other, sentBeforeWait)
	}
}
