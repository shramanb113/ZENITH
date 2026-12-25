package zenith

import (
	"fmt"
	"io"
	"os"

	"github.com/shramanb113/ZENITH/internal/ai/assetfetch"
	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/ai/modelspec"
)

// DownloadModel fetches the built-in model and its ONNX Runtime library into
// ~/.zenith, for a program built from the Go module, which carries neither.
// Call it before Open; progress is written to w (nil discards it). It returns
// at once when the files are compiled in or already there. It is the only call
// in this package that downloads anything, and it needs CGO_ENABLED=1: without
// it use WithAPIEmbedder or WithOllama instead.
func DownloadModel(w io.Writer) error {
	if err := localembedder.Available(); err != nil {
		return fmt.Errorf("%w: %v", ErrSemanticUnavailable, err)
	}
	if localembedder.Bundled() {
		return nil
	}
	spec, err := modelspec.Lookup(modelspec.DefaultID)
	if err != nil {
		return fmt.Errorf("zenith: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("zenith: %w", err)
	}
	model, lib := assetfetch.ModelPath(home, spec.ID), assetfetch.LibPath(home)
	if fileExists(model) && fileExists(lib) {
		return nil
	}
	if w == nil {
		w = io.Discard
	}
	if err := assetfetch.Fetch(w, spec, model, lib); err != nil {
		return fmt.Errorf("zenith: %w", err)
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
