package embedding

// remote.go — embedding models served over HTTP, chosen explicitly by the user:
// a local or networked Ollama, or an OpenAI-compatible API.
//
// Two rules hold for both. A failure is returned, never replaced by another
// model or by no vector at all. And no error carries the API key or the text
// being embedded: providers echo both into their errors, so only the message of
// an error reply is kept, and only when it repeats neither (see reason).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/shramanb113/ZENITH/internal/ingest/chunk"
)

// ErrRemote matches every failure of a remote embedding model.
var ErrRemote = errors.New("embedding model request failed")

// Providers.
const (
	ProviderOllama = "ollama"
	ProviderAPI    = "api"
)

const (
	defaultOllamaURL   = "http://localhost:11434"
	defaultOllamaModel = "nomic-embed-text"
	defaultAPIURL      = "https://api.openai.com"

	// maxRetries is how often a 429 or 5xx answer is tried again.
	maxRetries    = 4
	firstBackoff  = 500 * time.Millisecond
	maxRetryAfter = time.Minute // a longer Retry-After is reported, not waited out

	// maxRequestTokens keeps one request well inside provider limits (OpenAI
	// allows 300,000 tokens); the count is an estimate, hence the margin.
	maxRequestTokens = 100_000
	maxResponseBytes = 256 << 20

	// remoteTokenBudget is how much of one text is taken to be readable whole,
	// so that long documents are cut into passages as with the bundled model.
	// 512 is the smallest common window.
	remoteTokenBudget = 510
)

// RemoteConfig selects a remote model. A zero field takes the provider's default.
type RemoteConfig struct {
	URL    string // base URL; for the API, also accepted ending in /v1 or /embeddings
	Model  string // required for the API
	APIKey string // sent as a bearer token; empty sends none
	// AllowInsecureHTTP lets APIKey be sent over plain http to a host that is
	// not loopback, where anyone on the path can read it.
	AllowInsecureHTTP bool
	// QueryPrefix and DocumentPrefix are put before each query and document.
	// nil means the default for the model (see DefaultPrefixes).
	QueryPrefix    *string
	DocumentPrefix *string
	Timeout        time.Duration // per request
	BatchSize      int           // texts per request
	Concurrency    int           // requests in flight at once
}

// DefaultPrefixes returns the task prefixes a model's card asks for, or two
// empty strings.
//
//   - nomic-embed-text: "search_query: " / "search_document: ", required by
//     https://huggingface.co/nomic-ai/nomic-embed-text-v1.5
//   - E5 (small, base, large and multilingual): "query: " / "passage: ",
//     https://huggingface.co/intfloat/e5-small-v2
//   - mxbai-embed-large: a query prompt only,
//     https://huggingface.co/mixedbread-ai/mxbai-embed-large-v1
//   - Qwen3 embedding: a query instruction only,
//     https://huggingface.co/Qwen/Qwen3-Embedding-0.6B
func DefaultPrefixes(model string) (query, document string) {
	m := strings.ToLower(model)
	m = m[strings.LastIndex(m, "/")+1:]
	m, _, _ = strings.Cut(m, ":") // Ollama tag
	switch {
	case strings.HasPrefix(m, "nomic-embed-text"):
		return "search_query: ", "search_document: "
	case strings.HasPrefix(m, "mxbai-embed-large"):
		return "Represent this sentence for searching relevant passages: ", ""
	case strings.HasPrefix(m, "qwen3-embedding"):
		return "Instruct: Given a web search query, retrieve relevant passages that answer the query\nQuery:", ""
	}
	for _, family := range []string{"e5-small", "e5-base", "e5-large"} {
		if strings.HasPrefix(m, family) || strings.HasPrefix(m, "multilingual-"+family) {
			return "query: ", "passage: "
		}
	}
	return "", ""
}

// Remote is an Embedder backed by an HTTP model server.
type Remote struct {
	provider  string
	model     string
	endpoint  string
	name      string
	identity  string // name plus the query prefix, for the embedding cache
	queryPre  string
	docPre    string
	batch     int
	slots     int
	q         batcher
	pausedTo  atomic.Int64 // unix nanos: a rate limit holds every request until then
	budget    int
	client    *http.Client
	authorize func(*http.Request) // a closure, so printing Remote cannot show the key
	hide      func(string) string // removes the key from a provider's message
	dims      atomic.Int32
	sleep     func(context.Context, time.Duration) error
}

// Format prints the client by its name under every verb. Printing the fields
// would read the queue and the pause while requests change them.
func (r *Remote) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "Remote("+r.name+")") }

// NewOllama returns a model served by Ollama's /api/embed.
func NewOllama(cfg RemoteConfig) (*Remote, error) {
	if cfg.URL == "" {
		cfg.URL = defaultOllamaURL
	} else if !strings.Contains(cfg.URL, "://") && !strings.Contains(cfg.URL, "@") {
		cfg.URL = "http://" + cfg.URL // host:port, as OLLAMA_HOST is written
	}
	if cfg.Model == "" {
		cfg.Model = defaultOllamaModel
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 2 * time.Minute // the first call loads the model
	}
	if cfg.BatchSize == 0 {
		cfg.BatchSize = 32
	}
	if cfg.Concurrency == 0 {
		cfg.Concurrency = 2 // one machine, usually one GPU
	}
	return newRemote(ProviderOllama, cfg)
}

// NewOpenAI returns a model served by an OpenAI-compatible /v1/embeddings.
func NewOpenAI(cfg RemoteConfig) (*Remote, error) {
	if cfg.URL == "" {
		cfg.URL = defaultAPIURL
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = time.Minute
	}
	if cfg.BatchSize == 0 {
		cfg.BatchSize = 64 // several providers allow far fewer than OpenAI's 2048
	}
	if cfg.Concurrency == 0 {
		cfg.Concurrency = 8
	}
	return newRemote(ProviderAPI, cfg)
}

// NewRemote is NewOllama or NewOpenAI by provider name.
func NewRemote(provider string, cfg RemoteConfig) (*Remote, error) {
	switch provider {
	case ProviderOllama:
		return NewOllama(cfg)
	case ProviderAPI:
		return NewOpenAI(cfg)
	}
	return nil, fmt.Errorf("embedding: unknown provider %q", provider)
}

func newRemote(provider string, cfg RemoteConfig) (*Remote, error) {
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("embedding: the %s embedder needs a model name", provider)
	}
	// The URL is not quoted in these errors: a mistyped one can hold a secret.
	u, err := url.Parse(cfg.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("embedding: the %s URL must be http(s)://host[:port][/path]", provider)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("embedding: the %s URL must not carry a user, password or query", provider)
	}
	key := strings.TrimSpace(cfg.APIKey)
	for _, c := range key {
		if c <= ' ' || c > '~' {
			return nil, errors.New("embedding: the API key holds a space or a non-printable character")
		}
	}

	path := strings.TrimRight(u.Path, "/")
	switch {
	case provider == ProviderOllama:
		// A pasted endpoint or an OpenAI-style base would otherwise answer 404,
		// which reads as "model not pulled".
		for _, suffix := range []string{"/api/embed", "/api", "/v1"} {
			if p, ok := strings.CutSuffix(path, suffix); ok {
				path = p
				break
			}
		}
		path += "/api/embed"
	case strings.HasSuffix(path, "/embeddings"):
	case strings.HasSuffix(path, "/v1"):
		path += "/embeddings"
	default:
		path += "/v1/embeddings"
	}
	u.Path, u.RawPath = path, ""

	query, document := DefaultPrefixes(cfg.Model)
	if cfg.QueryPrefix != nil {
		query = *cfg.QueryPrefix
	}
	if cfg.DocumentPrefix != nil {
		document = *cfg.DocumentPrefix
	}

	name := provider + ":" + cfg.Model
	if provider == ProviderAPI {
		name = provider + ":" + u.Host + "/" + cfg.Model
	}
	// The document prefix is part of every stored vector, so it is part of the
	// identity an index records.
	if document != "" {
		sum := sha256.Sum256([]byte(document))
		name += fmt.Sprintf("+doc:%x", sum[:4])
	}

	identity := name + "|q:" + query
	// Two Ollama servers can hold different weights under one tag. The usual
	// local one is left out, so its cached vectors stay.
	if provider == ProviderOllama && u.Host != "localhost:11434" && u.Host != "127.0.0.1:11434" {
		identity += "|at:" + u.String()
	}

	budget := remoteTokenBudget
	if strings.Contains(strings.ToLower(cfg.Model), "all-minilm") {
		budget = 254
	}

	r := &Remote{
		provider: provider,
		model:    cfg.Model,
		endpoint: u.String(),
		name:     name,
		identity: identity,
		queryPre: query,
		docPre:   document,
		batch:    max(cfg.BatchSize, 1),
		slots:    max(cfg.Concurrency, 1),
		budget:   budget,
		client: &http.Client{
			Timeout:   cfg.Timeout,
			Transport: pooledTransport(max(cfg.Concurrency, 1)),
			// A redirect would send the document text somewhere the user did
			// not name.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		hide: func(s string) string {
			if key == "" {
				return s
			}
			return strings.ReplaceAll(s, key, "[key]")
		},
		authorize: func(req *http.Request) {
			if key != "" {
				req.Header.Set("Authorization", "Bearer "+key)
			}
		},
		sleep: sleepContext,
	}
	if ip := net.ParseIP(u.Hostname()); key != "" && u.Scheme == "http" && u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		if !cfg.AllowInsecureHTTP {
			return nil, errors.New("embedding: refusing to send the API key over plain http to a host that is not loopback; " +
				"use https, or opt in with AllowInsecureHTTP (--embed-allow-insecure-http, ZENITH_EMBED_ALLOW_INSECURE_HTTP=1)")
		}
		slog.Warn("embedding: the API key and document text go unencrypted over http", "host", u.Host)
	}
	return r, nil
}

// pooledTransport keeps one idle connection per request slot: the default
// keeps two, and a new connection (and handshake) per batch after that.
func pooledTransport(slots int) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = slots + 1
	return t
}

// Name is what an index records, to refuse vectors from another model.
func (r *Remote) Name() string { return r.name }

// CacheIdentity keys cached vectors; unlike Name it covers the query prefix.
func (r *Remote) CacheIdentity() string { return r.identity }

// IsRemote marks a model whose failures must be reported.
func (r *Remote) IsRemote() bool { return true }

// Dimensions is 0 until the first response, or until an index states it.
func (r *Remote) Dimensions() int { return int(r.dims.Load()) }

// AdoptDimensions records the vector size an existing index was built with, so
// that a model answering with another size is refused. It does nothing once a
// size is known.
func (r *Remote) AdoptDimensions(n int) {
	if n > 0 {
		r.dims.CompareAndSwap(0, int32(n))
	}
}

// CountTokens estimates; the server's tokenizer is not known.
func (r *Remote) CountTokens(text string) int { return chunk.Estimate(text) }

// TokenBudget is the longest text stored whole.
func (r *Remote) TokenBudget() int { return r.budget }

// Embed embeds a document.
func (r *Remote) Embed(ctx context.Context, text string) ([]float32, error) {
	vecs, err := r.EmbedBatch(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return vecs[0], nil
}

// EmbedQuery embeds a search query.
func (r *Remote) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	vecs, _, err := r.request(ctx, []string{r.queryPre + text})
	if err != nil {
		return nil, err
	}
	return vecs[0], nil
}

// EmbedBatch embeds documents, in as many requests as their number and size
// need. It returns every vector or an error.
func (r *Remote) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	return r.embedAll(ctx, r.docPre, texts)
}

// EmbedQueries is EmbedQuery for many queries, in as few requests.
func (r *Remote) EmbedQueries(ctx context.Context, texts []string) ([][]float32, error) {
	return r.embedAll(ctx, r.queryPre, texts)
}

func (r *Remote) embedAll(ctx context.Context, prefix string, texts []string) ([][]float32, error) {
	inputs := make([]string, len(texts))
	for i, t := range texts {
		inputs[i] = prefix + t
	}
	return r.submit(ctx, inputs)
}

func (r *Remote) errorf(format string, args ...any) error {
	return fmt.Errorf("%w: %s model %q: %w", ErrRemote, r.provider, r.model, fmt.Errorf(format, args...))
}

// request embeds inputs in one call, retrying while the server says to.
func (r *Remote) request(ctx context.Context, inputs []string) ([][]float32, int, error) {
	body, err := json.Marshal(struct {
		Model string   `json:"model"`
		Input []string `json:"input"`
	}{r.model, inputs})
	if err != nil {
		return nil, 0, r.errorf("encoding the request failed")
	}

	backoff := firstBackoff
	var waited int64 // the pause this request has already sat out
	for attempt := 0; ; attempt++ {
		if to := r.pausedTo.Load(); to > waited {
			if left := time.Until(time.Unix(0, to)); left > 0 {
				if err := r.sleep(ctx, left); err != nil {
					return nil, 0, r.errorf("%w", err)
				}
			}
			waited = to
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, 0, r.errorf("building the request failed")
		}
		req.Header.Set("Content-Type", "application/json")
		r.authorize(req)

		resp, err := r.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, r.errorf("%w", ctx.Err())
			}
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			hint := ""
			if r.provider == ProviderOllama {
				hint = " (is `ollama serve` running?)"
			}
			return nil, 0, r.errorf("cannot reach %s%s: %w", r.endpoint, hint, err)
		}

		if resp.StatusCode == http.StatusOK {
			vecs, err := r.decode(io.LimitReader(resp.Body, maxResponseBytes), len(inputs))
			resp.Body.Close()
			return vecs, 0, err
		}
		reply, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()

		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		wait := backoff + rand.N(backoff/4)
		if after, ok := retryAfter(resp.Header.Get("Retry-After")); ok {
			if after > maxRetryAfter {
				return nil, resp.StatusCode, r.errorf("HTTP %d: the server asks to wait %s", resp.StatusCode, after.Round(time.Second))
			}
			wait = after
		}
		if !retryable || attempt >= maxRetries {
			why := r.reason(reply, inputs)
			hint := r.statusHint(resp.StatusCode)
			// The provider's own words beat a guess.
			if why != "" && resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
				why, hint = ": "+why, ""
			} else if why != "" {
				why = ": " + why
			}
			return nil, resp.StatusCode, r.errorf("HTTP %d %s%s%s", resp.StatusCode, http.StatusText(resp.StatusCode), hint, why)
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			// The limit is the account's, so the other requests would be refused too.
			waited = time.Now().Add(wait).UnixNano()
			for old := r.pausedTo.Load(); waited > old && !r.pausedTo.CompareAndSwap(old, waited); old = r.pausedTo.Load() {
			}
		}
		if err := r.sleep(ctx, wait); err != nil {
			return nil, 0, r.errorf("%w", err)
		}
		backoff *= 2
	}
}

func (r *Remote) statusHint(code int) string {
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return " (the API key was refused or is missing)"
	case code == http.StatusNotFound && r.provider == ProviderOllama:
		return " (is the model pulled? `ollama pull <model>`)"
	case code == http.StatusNotFound:
		return " (check the URL and the model name)"
	case code == http.StatusBadRequest || code == http.StatusRequestEntityTooLarge:
		return " (check the model name; a text may be longer than the model accepts)"
	}
	return ""
}

// reason is the message of a provider's error reply, without the API key; ""
// when there is none or it repeats any of the text that was sent.
func (r *Remote) reason(reply []byte, inputs []string) string {
	var res struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  json.RawMessage `json:"detail"`
		Title   string          `json:"title"`
	}
	if json.Unmarshal(reply, &res) != nil {
		return ""
	}
	var nested struct {
		Message string `json:"message"`
	}
	var msg, detail string
	if json.Unmarshal(res.Error, &msg) != nil && json.Unmarshal(res.Error, &nested) == nil {
		msg = nested.Message
	}
	_ = json.Unmarshal(res.Detail, &detail)
	for _, alt := range []string{res.Message, detail, res.Title} {
		if msg == "" {
			msg = alt
		}
	}
	msg = r.hide(msg)
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > maxReason {
		msg = strings.ToValidUTF8(msg[:maxReason], "") + "…"
	}
	// A quoted run of the input, even a part of it, drops the whole message.
	const run = 12
	for _, in := range inputs {
		in = strings.Join(strings.Fields(in), " ")
		if len(in) >= 4 && len(in) <= run && strings.Contains(msg, in) {
			return ""
		}
		for i := 0; i+run <= len(msg); i++ {
			if strings.Contains(in, msg[i:i+run]) {
				return ""
			}
		}
	}
	return msg
}

const maxReason = 200

// decode reads one response holding want vectors, in input order.
func (r *Remote) decode(body io.Reader, want int) ([][]float32, error) {
	var res struct {
		Embeddings [][]float32 `json:"embeddings"` // Ollama
		Data       []struct {
			Index     *int      `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"` // OpenAI
	}
	if err := json.NewDecoder(body).Decode(&res); err != nil {
		return nil, r.errorf("the response is not the expected JSON")
	}
	vecs := res.Embeddings
	if r.provider == ProviderAPI {
		if len(res.Data) != want {
			return nil, r.errorf("got %d vectors for %d texts", len(res.Data), want)
		}
		vecs = make([][]float32, want)
		for _, d := range res.Data {
			if d.Index == nil || *d.Index < 0 || *d.Index >= want || vecs[*d.Index] != nil {
				return nil, r.errorf("the response has a missing, repeated or out-of-range index")
			}
			vecs[*d.Index] = d.Embedding
		}
	}
	if len(vecs) != want {
		return nil, r.errorf("got %d vectors for %d texts", len(vecs), want)
	}
	for _, v := range vecs {
		if len(v) == 0 {
			return nil, r.errorf("got an empty vector")
		}
		r.AdoptDimensions(len(v))
		if d := r.Dimensions(); len(v) != d {
			return nil, r.errorf("got a %d-dimensional vector, expected %d: the model behind this name has changed, re-index", len(v), d)
		}
	}
	return vecs, nil
}

// retryAfter reads a Retry-After header: seconds or an HTTP date.
func retryAfter(h string) (time.Duration, bool) {
	if s, err := strconv.Atoi(h); err == nil && s >= 0 {
		return time.Duration(min(s, 86_400)) * time.Second, true
	}
	if t, err := http.ParseTime(h); err == nil {
		return max(time.Until(t), 0), true
	}
	return 0, false
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
