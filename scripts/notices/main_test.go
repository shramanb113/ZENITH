package main

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

// needsModel skips a test that lists the real build's dependencies where the
// downloaded model is missing: go list cannot resolve the files it embeds, and
// only cgo builds fetch them.
func needsModel(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("internal/ai/localembedder/assets/model.onnx"); errors.Is(err, fs.ErrNotExist) {
		t.Skip("model not downloaded: go run scripts/download_assets.go")
	}
}

// The notices have to name everything that ends up inside the library.
func TestNoticesCoverTheLibrary(t *testing.T) {
	t.Chdir("../..")
	needsModel(t)
	text, err := notices("./cmd/libzenith")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ONNX Runtime", "gte-small", "Go runtime", "github.com/yalue/onnxruntime_go", "github.com/blevesearch/vellum", "golang.org/x/text"} {
		if !strings.Contains(text, want) {
			t.Errorf("no notice for %s", want)
		}
	}
}

func TestModuleWithoutALicenceFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/README.md", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := licences(dir); err == nil {
		t.Fatal("a module with no licence file was accepted")
	}
}

// The server links more than the library does.
func TestNoticesCoverTheServer(t *testing.T) {
	t.Chdir("../..")
	needsModel(t)
	text, err := notices("./cmd/zenith-mcp")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "github.com/prometheus/client_golang") {
		t.Error("no notice for a module only the server links")
	}
}
