//go:build !cgo || !windows

package localembedder

// GPU indexing is Windows only for now.
func gpuDir(Spec) string { return "" }

func (e *Embedder) attachGPU(string) error { return nil }
