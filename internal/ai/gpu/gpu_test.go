package gpu

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestInstallFetchesChecksAndSkips(t *testing.T) {
	var zipped bytes.Buffer
	z := zip.NewWriter(&zipped)
	w, _ := z.Create("native/a.dll")
	w.Write([]byte("library"))
	z.Close()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/pkg" {
			w.Write(zipped.Bytes())
			return
		}
		w.Write([]byte("model"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	files := []File{
		{Name: "a.dll", URL: srv.URL + "/pkg", Member: "native/a.dll", SHA256: sum([]byte("library"))},
		{Name: "m.onnx", URL: srv.URL + "/m", SHA256: sum([]byte("model"))},
	}
	for range 2 {
		if err := install(context.Background(), dir, files, nil); err != nil {
			t.Fatal(err)
		}
	}
	if hits != 2 {
		t.Fatalf("downloads = %d, want 2: the second run must skip", hits)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "a.dll")); string(got) != "library" {
		t.Fatalf("a.dll = %q", got)
	}
}

func TestInstallRefusesWrongContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("other")) }))
	defer srv.Close()
	dir := t.TempDir()
	err := install(context.Background(), dir, []File{{Name: "m.onnx", URL: srv.URL, SHA256: sum([]byte("model"))}}, nil)
	if err == nil {
		t.Fatal("wrong content was accepted")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("files left behind: %v", left)
	}
}

func TestBestPrefersTheCardWithItsOwnMemory(t *testing.T) {
	got, ok := Best([]Adapter{{Index: 0, VideoMemory: 128 << 20}, {Index: 1, VideoMemory: 4 << 30}})
	if !ok || got.Index != 1 {
		t.Fatalf("got %+v", got)
	}
	if _, ok := Best(nil); ok {
		t.Fatal("found an adapter in an empty list")
	}
}

func TestAdaptersOfThisMachine(t *testing.T) {
	for _, a := range Adapters() {
		t.Logf("%d %s %d MB", a.Index, a.Name, a.VideoMemory>>20)
	}
}
