//go:build ignore

// Run via: go run scripts/download_assets.go [-model <id>]
// (or go generate ./internal/ai/localembedder/...)
//
// Downloads the ONNX embedding model and the platform-specific onnxruntime
// shared library into internal/ai/localembedder/assets/, and records which model it
// fetched in assets/model.id (the index-file identity is derived from that file,
// so the binary and the indexes it writes cannot disagree about the model).
// The model/runtime files are gitignored and must be present before a CGO build.
//
//	-model <id>   registered model to bundle (default: the registry default;
//	              see internal/ai/modelspec)
//	-list         print the registered models and exit

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"

	"github.com/shramanb113/ZENITH/internal/ai/assetfetch"
	"github.com/shramanb113/ZENITH/internal/ai/modelspec"
)

// assetsPath resolves to internal/ai/localembedder/assets/ relative to the
// repository root, regardless of which directory go generate is called from.
func assetsPath() string {
	_, file, _, _ := goruntime.Caller(0)
	// file = .../ZENITH/scripts/download_assets.go
	// go up one level from scripts/ to reach the repo root
	root := filepath.Dir(filepath.Dir(file))
	return filepath.Join(root, "internal", "ai", "localembedder", "assets")
}

func main() {
	modelID := flag.String("model", modelspec.DefaultID, "registered model to bundle")
	list := flag.Bool("list", false, "list registered models and exit")
	flag.Parse()

	if *list {
		for _, m := range modelspec.Models() {
			def := ""
			if m.ID == modelspec.DefaultID {
				def = " (default)"
			}
			fmt.Printf("%-20s %3d dims  ~%d MB  %s%s\n", m.ID, m.Dims, m.SizeMB, m.Description, def)
		}
		return
	}
	spec, err := modelspec.Lookup(*modelID)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	dir := assetsPath()
	if err := assetfetch.Fetch(os.Stdout, spec, filepath.Join(dir, "model.onnx"), filepath.Join(dir, assetfetch.LibName(goruntime.GOOS))); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Written only after the model landed, so a failed download never leaves an
	// id that names a model that is not there.
	if err := os.WriteFile(filepath.Join(dir, "model.id"), []byte(spec.ID+"\n"), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "writing model.id: %v\n", err)
		os.Exit(1)
	}
}
