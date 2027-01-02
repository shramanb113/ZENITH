// Package modelpull downloads registry models into the models folder, for
// `zenith models pull` and the packages.
package modelpull

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/modelspec"
	"github.com/shramanb113/ZENITH/internal/store/fsx"
)

// Download fetches url to dest atomically (temp file + rename), returning the
// SHA-256 and size of what was written. With want set, a file with other bytes
// never reaches dest.
func Download(ctx context.Context, url, dest, want string) (sum string, n int64, err error) {
	client := &http.Client{Timeout: 30 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	// A file of its own: two downloads of one model may run at once.
	f, err := os.CreateTemp(filepath.Dir(dest), filepath.Base(dest)+".*.part")
	if err != nil {
		return "", 0, err
	}
	tmp := f.Name()
	_ = f.Chmod(0o644)
	h := sha256.New()
	n, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	if n == 0 {
		os.Remove(tmp)
		return "", 0, fmt.Errorf("empty response from %s", url)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if want != "" && got != want {
		os.Remove(tmp)
		return "", 0, fmt.Errorf("checksum mismatch for %s: got %s, want %s", url, got, want)
	}
	if err := fsx.Rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	return got, n, nil
}

// pinned is replaced in tests, which cannot serve the real files.
var pinned = modelspec.SHA256

// Pull installs the embedding model or reranker id into modelsDir/<id> and
// returns that folder.
func Pull(ctx context.Context, id, modelsDir string) (string, error) {
	type file struct{ url, name string }
	var files []file
	if spec, err := modelspec.Lookup(id); err == nil {
		id = spec.ID
		files = []file{{spec.ModelURL, "model.onnx"}, {spec.VocabURL, "vocab.txt"}, {spec.DenseURL, "dense.safetensors"}}
	} else if r, rerr := modelspec.LookupReranker(id); rerr == nil {
		id = r.ID
		files = []file{{r.ModelURL, "model.onnx"}}
	} else {
		return "", err
	}
	dir := filepath.Join(modelsDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for _, f := range files {
		if f.url == "" {
			continue
		}
		sum, _, err := Download(ctx, f.url, filepath.Join(dir, f.name), pinned(f.url))
		if err != nil {
			return "", fmt.Errorf("downloading %s: %w", f.name, err)
		}
		if f.name == "model.onnx" {
			_ = os.WriteFile(filepath.Join(dir, "model.sha256"), []byte(sum+"  model.onnx\n"), 0o644)
		}
	}
	return dir, nil
}
