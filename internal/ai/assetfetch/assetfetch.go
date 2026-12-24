// Package assetfetch downloads the embedding model and the onnxruntime library,
// and says where a binary that was built without them looks for them. It has no
// go:embed, so it works before anything has been downloaded.
package assetfetch

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"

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
}

var ortReleases = map[string]ortRelease{
	"windows/amd64": {
		url:      fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-win-x64-%s.zip", ORTVersion, ORTVersion),
		archive:  "zip",
		libInZip: fmt.Sprintf("onnxruntime-win-x64-%s/lib/onnxruntime.dll", ORTVersion),
		outName:  "onnxruntime.dll",
	},
	"linux/amd64": {
		url:      fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-linux-x64-%s.tgz", ORTVersion, ORTVersion),
		archive:  "tgz",
		libInZip: fmt.Sprintf("onnxruntime-linux-x64-%s/lib/libonnxruntime.so.%s", ORTVersion, ORTVersion),
		outName:  "libonnxruntime.so",
	},
	"darwin/arm64": {
		url:      fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-osx-arm64-%s.tgz", ORTVersion, ORTVersion),
		archive:  "tgz",
		libInZip: fmt.Sprintf("onnxruntime-osx-arm64-%s/lib/libonnxruntime.%s.dylib", ORTVersion, ORTVersion),
		outName:  "libonnxruntime.dylib",
	},
	"darwin/amd64": {
		url:      fmt.Sprintf("https://github.com/microsoft/onnxruntime/releases/download/v%s/onnxruntime-osx-x86_64-%s.tgz", ortVersionDarwinAmd64, ortVersionDarwinAmd64),
		archive:  "tgz",
		libInZip: fmt.Sprintf("onnxruntime-osx-x86_64-%s/lib/libonnxruntime.%s.dylib", ortVersionDarwinAmd64, ortVersionDarwinAmd64),
		outName:  "libonnxruntime.dylib",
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
	if err := downloadFile(spec.ModelURL, modelPath); err != nil {
		return fmt.Errorf("model download failed: %w", err)
	}
	fmt.Fprintf(w, "  %s\n", modelPath)
	fmt.Fprintf(w, "Downloading onnxruntime %s for %s...\n", VersionFor(platform), platform)
	data, err := fetchBytes(rel.url)
	if err != nil {
		return fmt.Errorf("onnxruntime download failed: %w", err)
	}
	extract := extractFromTGZ
	if rel.archive == "zip" {
		extract = extractFromZip
	}
	if err := extract(data, rel.libInZip, libPath+".part"); err != nil {
		return fmt.Errorf("onnxruntime extract failed: %w", err)
	}
	if err := os.Rename(libPath+".part", libPath); err != nil {
		return err
	}
	fmt.Fprintf(w, "  %s\n", libPath)
	return nil
}

// downloadFile writes url to dest through a temporary file, so an interrupted
// download never leaves a partial model where a loader would find it.
func downloadFile(url, dest string) error {
	data, err := fetchBytes(url)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dest+".part", data, 0o644); err != nil {
		return err
	}
	return os.Rename(dest+".part", dest)
}

func fetchBytes(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return io.ReadAll(resp.Body)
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
