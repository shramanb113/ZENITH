package modelpull

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type serve func(*http.Request) (*http.Response, error)

func (s serve) RoundTrip(r *http.Request) (*http.Response, error) { return s(r) }

// offline answers every request with body under status.
func offline(t *testing.T, status int, body string) *[]string {
	t.Helper()
	var asked []string
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = serve(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	return &asked
}

func TestPull(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	if _, err := Pull(ctx, "no-such-model", dir); err == nil {
		t.Error("an unknown model was pulled")
	}

	// The real files are pinned: other bytes are refused and not kept.
	offline(t, http.StatusOK, "not the model")
	if _, err := Pull(ctx, "labse", dir); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("wrong bytes: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "labse")); len(left) != 0 {
		t.Errorf("kept %v", left)
	}

	old := pinned
	t.Cleanup(func() { pinned = old })
	pinned = func(string) string { return "" }
	asked := offline(t, http.StatusOK, "bytes")
	got, err := Pull(ctx, "labse", dir)
	if err != nil || got != filepath.Join(dir, "labse") {
		t.Fatalf("%q %v", got, err)
	}
	for _, name := range []string{"model.onnx", "vocab.txt", "dense.safetensors", "model.sha256"} {
		if _, err := os.Stat(filepath.Join(got, name)); err != nil {
			t.Error(err)
		}
	}
	if len(*asked) != 3 {
		t.Errorf("asked for %v", *asked)
	}
	// A reranker is one file.
	asked = offline(t, http.StatusOK, "bytes")
	if _, err := Pull(ctx, "ms-marco-MiniLM-L-6-v2", dir); err != nil || len(*asked) != 1 {
		t.Errorf("reranker: asked for %v, %v", *asked, err)
	}

	blocked := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocked, nil, 0o600)
	if _, err := Pull(ctx, "labse", blocked); err == nil {
		t.Error("pulled into a file")
	}
}

func TestDownload_Failures(t *testing.T) {
	status, body := http.StatusNotFound, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	dir := t.TempDir()
	full := filepath.Join(dir, "taken")
	os.MkdirAll(filepath.Join(full, "child"), 0o755)
	fail := func(why, url, dest, want string) {
		t.Helper()
		if _, _, err := Download(context.Background(), url, dest, want); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s %s: %v, want %q", url, dest, err, why)
		}
	}
	dest := filepath.Join(dir, "f")
	fail("HTTP 404", srv.URL, dest, "")
	status = http.StatusOK
	fail("empty response", srv.URL, dest, "")
	body = "abc"
	fail("checksum mismatch", srv.URL, dest, strings.Repeat("0", 64))
	fail("missing protocol scheme", "://", dest, "")
	fail("unsupported protocol", "nope://x", dest, "")
	fail("", srv.URL, filepath.Join(dir, "no", "such", "f"), "")
	fail("", srv.URL, full, "")
	if left, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Error("a failed download left the file")
	}
}
