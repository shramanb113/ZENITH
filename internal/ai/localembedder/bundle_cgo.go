//go:build cgo

package localembedder

import _ "embed"

// The vocabulary is committed, so it is in the Go module and always compiled in.
// The model and the onnxruntime library are not (they are too big for git): a
// build compiles them in when they are in assets/ (see lib_*.go) and otherwise
// reads them from ~/.zenith (see assets.go).
//
//go:embed assets/vocab.txt
var vocabBytes []byte

// unavailable reports why no embedder can be built in this binary (nil: it can).
func unavailable() error { return nil }
