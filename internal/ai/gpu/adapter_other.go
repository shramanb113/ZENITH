//go:build !windows

package gpu

// Adapter is a graphics card as DirectML numbers them.
type Adapter struct {
	Index       int
	Name        string
	VideoMemory uint64
}

// Adapters lists nothing: GPU indexing is Windows only.
func Adapters() []Adapter { return nil }
