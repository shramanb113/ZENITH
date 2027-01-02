//go:build !amd64

package ann

// No assembly here: the pure Go kernels run. Tests assign useSIMD.
var useSIMD = false

func dotF32F16SIMD(*float32, *uint16, int) float64 { panic("ann: no SIMD") }

func dotF16F16SIMD(*uint16, *uint16, int) float64 { panic("ann: no SIMD") }
