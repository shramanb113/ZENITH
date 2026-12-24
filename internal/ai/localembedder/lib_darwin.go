//go:build cgo && darwin

package localembedder

import "embed"

// model.onnx and the onnxruntime library, when they are there at build time.
// The pattern also matches model.id, which is committed, so it never fails.
//
//go:embed assets/[ml]*
var assetFS embed.FS

const ortLibFilename = "zenith-ort-*.dylib"
