package webui

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/webui/app"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

const testHost = "127.0.0.1:7710"

func newTest(t *testing.T) (http.Handler, *collections.Manager) {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr, err := collections.New(collections.Config{Root: t.TempDir(), Log: quiet})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Wait(); _ = mgr.CloseAll() })
	return signedIn(New(Config{Manager: mgr, Log: quiet})), mgr
}

// signedIn serves s as to a browser that has opened its link.
func signedIn(s *Server) http.Handler {
	h := s.Handler("7710")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+s.secret)
		h.ServeHTTP(w, r)
	})
}

func folder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "My Notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

var sample = map[string]string{
	"refunds.md":  "# Refunds\n\nRefunds are accepted within 30 days of delivery.\n",
	"shipping.md": "# Shipping\n\nStandard shipping takes five business days.\n",
	"pay.go":      "package pay\n\n// Refund sends the money back.\nfunc Refund() {}\n",
}

func get(h http.Handler, target string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", target, nil)
	r.Host = testHost
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func post(h http.Handler, name string, args any, change ...func(*http.Request)) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]any{"args": []any{args}})
	r := httptest.NewRequest("POST", "/_gothic/rpc/"+name, strings.NewReader(string(body)))
	r.Host = testHost
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://"+testHost)
	for _, f := range change {
		f(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func result[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var out struct{ Result T }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Result
}

func message(t *testing.T, w *httptest.ResponseRecorder, status int) string {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body)
	}
	var out struct {
		Error struct{ Message string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Error.Message
}

func addSample(t *testing.T, h http.Handler, files map[string]string) app.AddResult {
	t.Helper()
	return result[app.AddResult](t, post(h, "AddFolder", app.AddArgs{Path: folder(t, files)}))
}

func TestRefusesForeignHosts(t *testing.T) {
	h, _ := newTest(t)
	for _, host := range []string{"evil.example", "evil.example:7710", "127.0.0.1.evil.example:7710", "127.0.0.1:1", "192.168.1.2:7710", ""} {
		for _, path := range []string{"/", "/style.css", "/_gothic/runtime.js"} {
			r := httptest.NewRequest("GET", path, nil)
			r.Host = host
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Errorf("GET %s with Host %q: status %d, want 403", path, host, w.Code)
			}
		}
	}
	for _, host := range []string{testHost, "localhost:7710", "LocalHost:7710"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("Host %q: status %d, want 200", host, w.Code)
		}
	}
}

func TestRefusesCrossOriginCalls(t *testing.T) {
	h, mgr := newTest(t)
	args := app.AddArgs{Path: folder(t, sample), Collection: "stolen"}
	cases := map[string]func(*http.Request){
		"foreign origin":   func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"other local port": func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:3000") },
		"null origin":      func(r *http.Request) { r.Header.Set("Origin", "null") },
		"no origin":        func(r *http.Request) { r.Header.Del("Origin") },
		"cross site":       func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"same site":        func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") },
		"form post":        func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") },
		"text post":        func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
	}
	for name, change := range cases {
		if w := post(h, "AddFolder", args, change); w.Code != 403 && w.Code != 415 {
			t.Errorf("%s: status %d, want 403 or 415: %s", name, w.Code, w.Body)
		}
	}
	if n := len(mgr.List()); n != 0 {
		t.Fatalf("%d collections were created by refused requests", n)
	}
}

func TestEmptyPage(t *testing.T) {
	h, _ := newTest(t)
	w := get(h, "/")
	body := w.Body.String()
	for _, want := range []string{"Nothing is indexed here yet", "Add folder", "0 files indexed", `href="/style.css"`, "data-gothic-state"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "http://cdn") || strings.Contains(body, `src="http`) {
		t.Error("page loads something from elsewhere")
	}
}

func TestPolicyAllowsExactlyThePagesScripts(t *testing.T) {
	h, _ := newTest(t)
	w := get(h, "/")
	policy := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(policy, want) {
			t.Errorf("policy %q lacks %q", policy, want)
		}
	}
	if strings.Contains(policy, "unsafe") {
		t.Errorf("policy %q is unsafe", policy)
	}
	for _, m := range regexp.MustCompile(`(?s)<script([^>]*)>(.*?)</script>`).FindAllStringSubmatch(w.Body.String(), -1) {
		attrs, body := m[1], m[2]
		if strings.Contains(attrs, "application/json") || strings.Contains(attrs, "src=") {
			continue
		}
		sum := sha256.Sum256([]byte(body))
		if hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(policy, hash) {
			t.Errorf("inline script %q is not allowed by %q", body, policy)
		}
	}
	src := regexp.MustCompile(`src="(/_gothic/modules/[^"]+)"`).FindStringSubmatch(w.Body.String())
	if src == nil {
		t.Fatal("page has no module script")
	}
	for _, path := range []string{src[1], "/_gothic/runtime.js", "/style.css"} {
		if got := get(h, path); got.Code != 200 || got.Body.Len() == 0 {
			t.Errorf("GET %s: status %d", path, got.Code)
		}
	}
}

func TestAddFolderAndSearch(t *testing.T) {
	h, _ := newTest(t)
	added := addSample(t, h, sample)
	if added.Overview.Collection != "my-notes" || added.Overview.Indexed != "3 files indexed" || added.Overview.Empty {
		t.Fatalf("overview %+v", added.Overview)
	}
	if !strings.Contains(added.Message, "3 files") {
		t.Errorf("message %q", added.Message)
	}

	res := result[app.SearchResult](t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: "when are refunds accepted"}))
	if len(res.Passages) == 0 {
		t.Fatal("no passages")
	}
	p := res.Passages[0]
	if p.N != 1 || p.Source != "My Notes/refunds.md" || !strings.HasPrefix(p.Location, "line") || p.Code {
		t.Errorf("first passage %+v", p)
	}
	if !filepath.IsAbs(p.Path) {
		t.Errorf("path %q is not the full path", p.Path)
	}
	if p.Percent <= 0 || p.Percent > 100 || p.Score == "" {
		t.Errorf("relevance %d %q", p.Percent, p.Score)
	}
	var text, hits strings.Builder
	for _, s := range p.Segments {
		text.WriteString(s.Text)
		if s.Hit {
			hits.WriteString(s.Text + "|")
		}
	}
	if !strings.Contains(text.String(), "Refunds are accepted within 30 days") {
		t.Errorf("text %q", text.String())
	}
	if !strings.Contains(hits.String(), "Refunds|") || !strings.Contains(hits.String(), "accepted|") || strings.Contains(hits.String(), "delivery") {
		t.Errorf("highlighted %q", hits.String())
	}
	for _, v := range []string{res.AnswerTokens, res.FullTokens, res.Elapsed, res.Files} {
		if v == "" {
			t.Errorf("missing figure in %+v", res)
		}
	}

	// A code file is set in monospace.
	res = result[app.SearchResult](t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: "func Refund sends money"}))
	if len(res.Passages) == 0 || !res.Passages[0].Code {
		t.Errorf("code passage %+v", res.Passages)
	}
}

// The comparison is the cited files, whole: not every indexed file.
func TestFiguresAreMeasured(t *testing.T) {
	h, _ := newTest(t)
	long := "# Harbour\n\nThe zeppelin mooring fee is nine crowns.\n\n" + strings.Repeat("## Part\n\nUnrelated prose about gardening and soil.\n\n", 300)
	addSample(t, h, map[string]string{"harbour.md": long, "other.md": strings.Repeat("Completely different words here. ", 500)})
	res := result[app.SearchResult](t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: "zeppelin mooring fee"}))
	if res.Files != "1 cited file" {
		t.Fatalf("files %q", res.Files)
	}
	want := (len([]rune(strings.TrimSuffix(long, "\n"))) + 3) / 4
	got := parseNumber(t, res.FullTokens)
	if got < want*9/10 || got > want*11/10 {
		t.Errorf("full tokens %d, the file is about %d", got, want)
	}
	if answer := parseNumber(t, res.AnswerTokens); answer <= 0 || answer >= got {
		t.Errorf("answer tokens %d of %d", answer, got)
	}
}

func parseNumber(t *testing.T, s string) int {
	t.Helper()
	n := 0
	for _, r := range strings.ReplaceAll(s, ",", "") {
		if r < '0' || r > '9' {
			t.Fatalf("%q is not a number", s)
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func TestNothingRelevant(t *testing.T) {
	h, _ := newTest(t)
	addSample(t, h, sample)
	res := result[app.SearchResult](t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: "qqqqq xxxxxxx vvvvvvv"}))
	if len(res.Passages) != 0 {
		t.Errorf("passages %+v", res.Passages)
	}
}

// Indexed text is shown, never run.
func TestIndexedTextIsEscaped(t *testing.T) {
	h, _ := newTest(t)
	const attack = `</script><img src=x onerror=alert(1)> refunds`
	addSample(t, h, map[string]string{"a.md": attack})
	w := get(h, "/?c=my-notes&q=refunds")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "&lt;/script&gt;") {
		t.Fatalf("status %d, passage not shown: %s", w.Code, body)
	}
	if strings.Contains(body, "<img") {
		t.Error("indexed text reached the page as HTML")
	}
}

func TestPageWithQueryShowsTheAnswer(t *testing.T) {
	h, _ := newTest(t)
	addSample(t, h, sample)
	body := get(h, "/?c=my-notes&q=refunds").Body.String()
	for _, want := range []string{"This answer", "Reading the cited files in full", "My Notes/refunds.md", `class=" hit"`, "3 files indexed"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if body := get(h, "/?c=nope&q=refunds").Body.String(); !strings.Contains(body, "3 files indexed") {
		t.Error("an unknown collection in the address does not fall back to one that exists")
	}
}

func TestSearchErrors(t *testing.T) {
	h, _ := newTest(t)
	addSample(t, h, sample)
	if m := message(t, post(h, "Search", app.SearchArgs{Collection: "nope", Query: "x"}), 404); !strings.Contains(m, "nope") {
		t.Errorf("message %q", m)
	}
	message(t, post(h, "Search", app.SearchArgs{Collection: "../..", Query: "x"}), 400)
	message(t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: "  "}), 400)
	message(t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: strings.Repeat("a", 5000)}), 400)
}

func TestAddFolderErrors(t *testing.T) {
	h, mgr := newTest(t)
	dir := folder(t, sample)
	for name, args := range map[string]app.AddArgs{
		"no path":        {},
		"missing folder": {Path: filepath.Join(dir, "absent")},
		"a file":         {Path: filepath.Join(dir, "pay.go")},
		"bad name":       {Path: dir, Collection: "../up"},
		"bad path":       {Path: "a\x00b"},
		"nothing in it":  {Path: t.TempDir(), Collection: "hollow"},
	} {
		if m := message(t, post(h, "AddFolder", args), 400); m == "" {
			t.Errorf("%s: no message", name)
		}
	}
	if n := len(mgr.List()); n != 0 {
		t.Errorf("%d collections left behind by failures", n)
	}
	// A path pasted from Explorer comes in quotes.
	added := result[app.AddResult](t, post(h, "AddFolder", app.AddArgs{Path: `"` + dir + `"`, Collection: "notes"}))
	if added.Overview.Collection != "notes" {
		t.Errorf("collection %q", added.Overview.Collection)
	}
	o := result[app.Overview](t, post(h, "Describe", app.OverviewArgs{Collection: "notes"}))
	if o.Indexed != "3 files indexed" || len(o.Collections) != 1 {
		t.Errorf("overview %+v", o)
	}
}

// brokenStore panics in every call. A nil manager would do that too, but through
// a real fault, and recovering one can crash Go on some Windows CPUs
// (golang/go#81238).
type brokenStore struct{ Store }

func (brokenStore) Names() []string     { panic("broken store") }
func (brokenStore) ValidID(string) bool { return true }
func (brokenStore) With(context.Context, string, func(*zenith.DB) error) error {
	panic("broken store")
}

func TestPanicAnswers500(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := signedIn(New(Config{Log: quiet, Store: brokenStore{}}))
	for _, w := range []*httptest.ResponseRecorder{get(h, "/"), post(h, "Search", app.SearchArgs{Collection: "a", Query: "b"})} {
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "goroutine") {
			t.Errorf("status %d: %s", w.Code, w.Body)
		}
	}
}

func TestPageWithAQuestionItCannotAnswer(t *testing.T) {
	h, _ := newTest(t)
	addSample(t, h, sample)
	w := get(h, "/?q="+strings.Repeat("a", maxQuery+1))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "That did not work") {
		t.Errorf("status %d", w.Code)
	}
}

// When the answer is no smaller than the files it cites, the page says why.
func TestSmallFilesAreSaidToBeSmall(t *testing.T) {
	h, _ := newTest(t)
	addSample(t, h, sample)
	res := result[app.SearchResult](t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: "refunds"}))
	if want := parseNumber(t, res.FullTokens) <= parseNumber(t, res.AnswerTokens); res.Small != want || !want {
		t.Errorf("small %v for answer %s and files %s", res.Small, res.AnswerTokens, res.FullTokens)
	}
	addSample(t, h, map[string]string{"long.md": "# Warranty\n\n" + strings.Repeat("The warranty covers parts and labour for one year.\n\n", 400)})
	res = result[app.SearchResult](t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: "warranty"}))
	if res.Small {
		t.Errorf("a long file called small: answer %s, files %s", res.AnswerTokens, res.FullTokens)
	}
}
