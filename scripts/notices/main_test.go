package main

import (
	"os"
	"strings"
	"testing"
)

// The notices have to name everything that ends up inside the library.
func TestNoticesCoverTheLibrary(t *testing.T) {
	t.Chdir("../..")
	text, err := notices()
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
