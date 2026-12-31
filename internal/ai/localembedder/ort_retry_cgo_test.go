//go:build cgo

package localembedder

import (
	"path/filepath"
	"testing"

	ort "github.com/yalue/onnxruntime_go"
)

// A runtime that cannot be loaded (the GPU one, under a newer Go binding) must
// not stop the bundled one from loading afterwards.
func TestInitORTAfterFailure(t *testing.T) {
	if ort.IsInitialized() {
		t.Skip("onnxruntime is already loaded in this process; run this test alone")
	}
	if initORT(filepath.Join(t.TempDir(), "onnxruntime.dll")) == nil {
		t.Fatal("loading a missing runtime succeeded")
	}
	path, err := ortLibPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := initORT(path); err != nil {
		t.Fatalf("bundled runtime after a failed load: %v", err)
	}
}
