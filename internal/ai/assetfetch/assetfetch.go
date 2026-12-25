// Package assetfetch downloads the embedding model and the onnxruntime library,
// and says where a binary that was built without them looks for them. It has no
// go:embed, so it works before anything has been downloaded.
package assetfetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/modelspec"
)

// ORTVersion is the onnxruntime release ZENITH is built against.
const ORTVersion = "1.25.0"

// Microsoft stopped publishing osx-x86_64 (Intel macOS) onnxruntime builds
// after v1.23.0 (v1.24.0 doesn't exist; v1.25.0 is arm64-only) — the same
// Intel-macOS sunset that forced the release workflow's darwin-amd64 CI leg
// onto macos-26-intel. go.mod's onnxruntime_go is downgraded to v1.25.0,
// whose vendored header requests ORT_API_VERSION 23 — satisfied by both this
// older darwin/amd64 runtime (which implements exactly 23) and the v1.25.0
// runtime every other platform uses (whose GetApi is `version <=
// ORT_API_VERSION`, so a lower request against its newer, superset API
// still succeeds). Bump this one platform again if Microsoft resumes
// shipping Intel macOS, or drop it if ZENITH drops Intel macOS support.
const ortVersionDarwinAmd64 = "1.23.0"

type ortRelease struct {
	url      string
	archive  string // "zip" or "tgz"
	libInZip string // path of the .dll/.so/.dylib inside the archive
	outName  string // name to save to assets/
	sha256   string // of the archive, as the release page publishes it
}

var ortReleases = map[string]ortRelease{
	"windows/amd64": {
		url:      fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-win-x64-%s.zip", ORTVersion, ORTVersion),
		archive:  "zip",
		libInZip: fmt.Sprintf("onnxruntime-win-x64-%s/lib/onnxruntime.dll", ORTVersion),
		outName:  "onnxruntime.dll",
		sha256:   "da753f762bf2400e7191ec594086b186a7051d5af8dc886f6e2020c2403df738",
	},
	"linux/amd64": {
		url:      fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-linux-x64-%s.tgz", ORTVersion, ORTVersion),
		archive:  "tgz",
		libInZip: fmt.Sprintf("onnxruntime-linux-x64-%s/lib/libonnxruntime.so.%s", ORTVersion, ORTVersion),
		outName:  "libonnxruntime.so",
		sha256:   "e0a8998e70416801f9a634a8ea1d369a255ff109741469f9d99cf369a46a1492",
	},
	"darwin/arm64": {
		url:      fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-osx-arm64-%s.tgz", ORTVersion, ORTVersion),
		archive:  "tgz",
		libInZip: fmt.Sprintf("onnxruntime-osx-arm64-%s/lib/libonnxruntime.%s.dylib", ORTVersion, ORTVersion),
		outName:  "libonnxruntime.dylib",
		sha256:   "65405dc8793c86cadb98b5e07f6d3bdde84f8300f1b030d4736b41c17610d6c1",
	},
	"darwin/amd64": {
		url:      fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-osx-x86_64-%s.tgz", ortVersionDarwinAmd64, ortVersionDarwinAmd64),
		archive:  "tgz",
		libInZip: fmt.Sprintf("onnxruntime-osx-x86_64-%s/lib/libonnxruntime.%s.dylib", ortVersionDarwinAmd64, ortVersionDarwinAmd64),
		outName:  "libonnxruntime.dylib",
		sha256:   "a8e43edcaa349cbfc51578a7fc61ea2b88793ccf077b4bc65aca58999d20cf0f",
	},
}

// ortVersionFor reports which onnxruntime version a given platform's release
// actually came from, so callers can log the real version instead of the
// cross-platform default when they differ (see ortVersionDarwinAmd64 above).
func VersionFor(platform string) string {
	if platform == "darwin/amd64" {
		return ortVersionDarwinAmd64
	}
	return ORTVersion
}

// LibName is the onnxruntime library's file name on goos.
func LibName(goos string) string {
	switch goos {
	case "windows":
		return "onnxruntime.dll"
	case "darwin":
		return "libonnxruntime.dylib"
	}
	return "libonnxruntime.so"
}

// ModelPath is where a downloaded model lives: the layout of `zenith models pull`.
func ModelPath(home, id string) string {
	return filepath.Join(home, ".zenith", "models", id, "model.onnx")
}

// LibPath is where a downloaded onnxruntime library lives.
func LibPath(home string) string {
	v := VersionFor(goruntime.GOOS + "/" + goruntime.GOARCH)
	return filepath.Join(home, ".zenith", "runtime", v, LibName(goruntime.GOOS))
}

// Fetch downloads spec's model to modelPath and this platform's onnxruntime
// library to libPath, logging to w.
func Fetch(w io.Writer, spec modelspec.Spec, modelPath, libPath string) error {
	platform := goruntime.GOOS + "/" + goruntime.GOARCH
	rel, ok := ortReleases[platform]
	if !ok {
		return fmt.Errorf("unsupported platform: %s", platform)
	}
	for _, p := range []string{modelPath, libPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "Downloading %s (~%d MB) from HuggingFace...\n", spec.ID, spec.SizeMB)
	// A model with its own vocabulary or dense layer needs them beside it.
	dir := filepath.Dir(modelPath)
	files := []struct{ url, path string }{{spec.ModelURL, modelPath}}
	if spec.VocabURL != "" {
		files = append(files, struct{ url, path string }{spec.VocabURL, filepath.Join(dir, "vocab.txt")})
	}
	if spec.DenseURL != "" {
		files = append(files, struct{ url, path string }{spec.DenseURL, filepath.Join(dir, "dense.safetensors")})
	}
	for _, f := range files {
		if err := downloadFile(f.url, f.path, checksumFor(f.url)); err != nil {
			return fmt.Errorf("model download failed: %w", err)
		}
		fmt.Fprintf(w, "  %s\n", f.path)
	}
	fmt.Fprintf(w, "Downloading onnxruntime %s for %s...\n", VersionFor(platform), platform)
	var data bytes.Buffer
	if err := fetch(&data, rel.url, rel.sha256); err != nil {
		return fmt.Errorf("onnxruntime download failed: %w", err)
	}
	extract := extractFromTGZ
	if rel.archive == "zip" {
		extract = extractFromZip
	}
	if err := extract(data.Bytes(), rel.libInZip, libPath+".part"); err != nil {
		return fmt.Errorf("onnxruntime extract failed: %w", err)
	}
	if err := os.Rename(libPath+".part", libPath); err != nil {
		return err
	}
	fmt.Fprintf(w, "  %s\n", libPath)
	return nil
}

// checksumFor is replaced in tests.
var checksumFor = modelspec.SHA256

// downloadFile writes url to dest through a temporary file, so neither an
// interrupted download nor one with the wrong contents reaches dest.
func downloadFile(url, dest, sum string) error {
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = fetch(f, url, sum)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dest)
}

var client = &http.Client{Timeout: 30 * time.Minute}

// fetch copies url into w and fails unless the bytes have the SHA-256 sum.
func fetch(w io.Writer, url, sum string) error {
	if sum == "" {
		return fmt.Errorf("no pinned checksum for %s", url)
	}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, h), resp.Body); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", url, got, sum)
	}
	return nil
}

func extractFromZip(data []byte, target, dest string) error {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range r.File {
		if f.Name == target {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			out, err := os.Create(dest)
			if err != nil {
				return err
			}
			defer out.Close()
			_, err = io.Copy(out, rc)
			return err
		}
	}
	return fmt.Errorf("file %q not found in zip", target)
}

func extractFromTGZ(data []byte, target, dest string) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if strings.TrimPrefix(hdr.Name, "./") == target || hdr.Name == target {
			out, err := os.Create(dest)
			if err != nil {
				return err
			}
			defer out.Close()
			_, err = io.Copy(out, tr)
			return err
		}
	}
	return fmt.Errorf("file %q not found in tgz", target)
}
