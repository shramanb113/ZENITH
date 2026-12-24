// Command zenith-assets downloads the embedding model and the onnxruntime
// library for a build that does not carry them: anything built from the Go
// module rather than from a release archive or a checkout with its assets.
//
//	go run github.com/shramanb113/ZENITH/cmd/zenith-assets@latest
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/shramanb113/ZENITH/internal/ai/assetfetch"
	"github.com/shramanb113/ZENITH/internal/ai/modelspec"
)

func main() {
	modelID := flag.String("model", modelspec.DefaultID, "registered model to download")
	flag.Parse()
	spec, err := modelspec.Lookup(*modelID)
	if err == nil {
		var home string
		if home, err = os.UserHomeDir(); err == nil {
			err = assetfetch.Fetch(os.Stdout, spec, assetfetch.ModelPath(home, spec.ID), assetfetch.LibPath(home))
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "zenith-assets:", err)
		os.Exit(1)
	}
}
