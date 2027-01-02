package modelpull

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// A second download of the same file that fails must not spoil the first.
func TestDownload_TwoAtOnce(t *testing.T) {
	sent, finish := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			w.Header().Set("Content-Length", "6")
			_, _ = io.WriteString(w, "abc") // and no more
			return
		}
		_, _ = io.WriteString(w, "abcdef")
		w.(http.Flusher).Flush()
		close(sent)
		<-finish
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "model.onnx")
	first := make(chan error, 1)
	go func() {
		_, _, err := Download(context.Background(), srv.URL+"/whole", dest, "")
		first <- err
	}()
	<-sent
	if _, _, err := Download(context.Background(), srv.URL+"/broken", dest, ""); err == nil {
		t.Error("a cut-off download succeeded")
	}
	close(finish)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "abcdef" {
		t.Fatalf("saved %q: %v", b, err)
	}
	if left, _ := filepath.Glob(dest + "*.part"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
