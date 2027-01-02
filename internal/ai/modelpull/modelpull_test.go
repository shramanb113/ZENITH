package modelpull

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownload_KeepsOnlyTheExpectedBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("model"))
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "model.onnx")
	if _, _, err := Download(context.Background(), srv.URL, dest, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong bytes accepted")
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("wrong bytes were kept")
	}
	if _, n, err := Download(context.Background(), srv.URL, dest, ""); err != nil || n != 5 {
		t.Fatalf("%d %v", n, err)
	}
}

func TestPull_UnknownModel(t *testing.T) {
	dir := t.TempDir()
	if _, err := Pull(context.Background(), "no-such-model", dir); err == nil {
		t.Fatal("no error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Error("a folder was made for an unknown model")
	}
}
