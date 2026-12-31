// Package gpu fetches the files GPU indexing needs and picks the adapter to
// run on. GPU indexing is Windows (x64) only: it goes through DirectML.
package gpu

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
)

// File is one file of the GPU setup. It is downloaded from URL; Member, when
// set, names it inside the zip archive found there.
type File struct {
	Name, URL, Member, SHA256 string
	DownloadMB                int
}

// Files are pinned: a download that does not match its checksum is refused.
var Files = []File{
	{
		Name:   "onnxruntime.dll",
		URL:    "https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime.directml/1.23.0/microsoft.ml.onnxruntime.directml.1.23.0.nupkg",
		Member: "runtimes/win-x64/native/onnxruntime.dll",
		SHA256: "f5131591edac6b0a8090d0e329040a49319d7a689cb5b465235fbf7030fa8027", DownloadMB: 13,
	},
	{
		Name:   "DirectML.dll",
		URL:    "https://api.nuget.org/v3-flatcontainer/microsoft.ai.directml/1.15.4/microsoft.ai.directml.1.15.4.nupkg",
		Member: "bin/x64-win/DirectML.dll",
		SHA256: "9c9e6d822561c6c41b90e6994b3e8857cf1d66dbfb1e0c4c799c7c89b4e92da1", DownloadMB: 202,
	},
	{
		Name:   "model_fp16.onnx",
		URL:    "https://huggingface.co/Xenova/gte-small/resolve/5927d1727bb12db490052a1b33265ad78058de08/onnx/model_fp16.onnx",
		SHA256: "e90c7b4d19ed915613c6df8fc3d60502b0f055b177c3302461a6256230ff2a5e", DownloadMB: 67,
	},
}

// DefaultDir is where Install puts the files and where indexing looks for them.
func DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".zenith", "gpu")
}

// Ready reports whether dir holds every file. Contents are checked by Install,
// not here.
func Ready(dir string) bool {
	if dir == "" {
		return false
	}
	for _, f := range Files {
		if _, err := os.Stat(filepath.Join(dir, f.Name)); err != nil {
			return false
		}
	}
	return true
}

// Install downloads into dir whatever is missing or does not match, and calls
// say, when it is not nil, with a line about each step.
func Install(ctx context.Context, dir string, say func(string)) error {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return errors.New("zenith: GPU indexing needs Windows on x64")
	}
	return install(ctx, dir, Files, say)
}

func install(ctx context.Context, dir string, files []File, say func(string)) error {
	if say == nil {
		say = func(string) {}
	}
	if dir == "" {
		return errors.New("zenith: no folder for the GPU files")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		dst := filepath.Join(dir, f.Name)
		if sum, err := sumOf(dst); err == nil && sum == f.SHA256 {
			say(f.Name + ": already there")
			continue
		}
		say(fmt.Sprintf("%s: downloading %d MB", f.Name, f.DownloadMB))
		if err := fetch(ctx, dir, dst, f); err != nil {
			return fmt.Errorf("zenith: %s: %w", f.Name, err)
		}
	}
	return nil
}

// fetch leaves dst only when what arrived matches the checksum.
func fetch(ctx context.Context, dir, dst string, f File) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", res.Status)
	}
	got, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		return err
	}
	defer os.Remove(got.Name())
	defer got.Close()
	size, err := io.Copy(got, res.Body)
	if err != nil {
		return err
	}
	var src io.Reader = io.NewSectionReader(got, 0, size)
	if f.Member != "" {
		z, err := zip.NewReader(got, size)
		if err != nil {
			return err
		}
		m, err := z.Open(f.Member)
		if err != nil {
			return err
		}
		defer m.Close()
		src = m
	}
	out, err := os.CreateTemp(dir, "file-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name()) // gone already once it has been renamed
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), src)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != f.SHA256 {
		return fmt.Errorf("checksum does not match, got %s", sum)
	}
	return os.Rename(out.Name(), dst)
}

func sumOf(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
