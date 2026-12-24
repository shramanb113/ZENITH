package assetfetch

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/modelspec"
)

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func TestFetchRefusesWrongChecksum(t *testing.T) {
	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	f, _ := zw.Create("lib/ort")
	f.Write([]byte("library"))
	zw.Close()
	files := map[string][]byte{"/model": []byte("model"), "/vocab": []byte("vocab"), "/ort.zip": zipped.Bytes()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(files[r.URL.Path]) }))
	defer srv.Close()

	platform := goruntime.GOOS + "/" + goruntime.GOARCH
	was, had := ortReleases[platform]
	wasSum := checksumFor
	t.Cleanup(func() {
		checksumFor = wasSum
		if had {
			ortReleases[platform] = was
		} else {
			delete(ortReleases, platform)
		}
	})
	pins := map[string]string{srv.URL + "/model": sum(files["/model"]), srv.URL + "/vocab": sum(files["/vocab"])}
	checksumFor = func(url string) string { return pins[url] }
	rel := ortRelease{url: srv.URL + "/ort.zip", archive: "zip", libInZip: "lib/ort", sha256: sum(files["/ort.zip"])}
	ortReleases[platform] = rel
	spec := modelspec.Spec{ID: "t", ModelURL: srv.URL + "/model", VocabURL: srv.URL + "/vocab"}

	dir := t.TempDir()
	model, lib := filepath.Join(dir, "m", "model.onnx"), filepath.Join(dir, "r", "ort")
	if err := Fetch(io.Discard, spec, model, lib); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{model, filepath.Join(dir, "m", "vocab.txt"), lib} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}

	// A changed runtime archive is not extracted.
	rel.sha256 = sum([]byte("other"))
	ortReleases[platform] = rel
	lib2 := filepath.Join(dir, "r2", "ort")
	if err := Fetch(io.Discard, spec, model, lib2); err == nil {
		t.Fatal("accepted an archive with the wrong checksum")
	}
	// A changed or unlisted model is not installed.
	for _, pin := range []string{sum([]byte("other")), ""} {
		pins[spec.ModelURL] = pin
		bad := filepath.Join(dir, "bad", "model.onnx")
		if err := Fetch(io.Discard, spec, bad, lib2); err == nil {
			t.Fatalf("accepted a model with pin %q", pin)
		}
		for _, p := range []string{bad, bad + ".part", lib2} {
			if _, err := os.Stat(p); err == nil {
				t.Fatalf("%s was written", p)
			}
		}
	}
}

func TestEveryDownloadIsPinned(t *testing.T) {
	for p, r := range ortReleases {
		if len(r.sha256) != 64 {
			t.Errorf("%s: onnxruntime archive has no checksum", p)
		}
	}
}
