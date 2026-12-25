package localembedder

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"

	"github.com/shramanb113/ZENITH/internal/ai/assetfetch"
)

// ErrNoAssets says how to get the files a build from the Go module lacks.
var ErrNoAssets = errNoAssets

var errNoAssets = errors.New("localembedder: this binary was built without the embedding model; " +
	"run `go run github.com/shramanb113/ZENITH/cmd/zenith-assets@latest` once, or use a release build")

// Available reports why this build cannot run a local model, or nil.
func Available() error { return unavailable() }

// embeddedAsset returns a file compiled into this binary, or nil.
func embeddedAsset(name string) []byte {
	b, _ := assetFS.ReadFile("assets/" + name)
	return b
}

// Bundled reports whether the model and the onnxruntime library are compiled
// into this binary.
func Bundled() bool {
	for _, name := range []string{"model.onnx", assetfetch.LibName(runtime.GOOS)} {
		if _, err := fs.Stat(assetFS, "assets/"+name); err != nil {
			return false
		}
	}
	return true
}

// defaultModel returns the bytes of the model named by BundledID: compiled in,
// or downloaded to ~/.zenith.
func defaultModel() ([]byte, error) {
	if err := unavailable(); err != nil {
		return nil, err
	}
	if b := embeddedAsset("model.onnx"); b != nil {
		return b, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return readAsset(assetfetch.ModelPath(home, BundledID()))
}

// ortLibPath returns a loadable path of the onnxruntime library.
func ortLibPath() (string, error) {
	if b := embeddedAsset(assetfetch.LibName(runtime.GOOS)); b != nil {
		return extractToTemp(b, ortLibFilename)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := assetfetch.LibPath(home)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("%w (%v)", errNoAssets, err)
	}
	return path, nil
}

func readAsset(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", errNoAssets, err)
	}
	return b, nil
}
