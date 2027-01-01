package ann

import "golang.org/x/sys/cpu"

// useSIMD needs AVX (which cpu reports only if the OS saves the ymm registers)
// and F16C, the float16 conversion, which cpu does not report. Tests clear it.
var useSIMD = cpu.X86.HasAVX && cpuid1ECX()&(1<<29) != 0

// cpuid1ECX returns the feature flags in ECX of CPUID leaf 1.
func cpuid1ECX() uint32

// The kernels read n elements from each pointer; n is a positive multiple of 16.

//go:noescape
func dotF32F16SIMD(q *float32, v *uint16, n int) float64

//go:noescape
func dotF16F16SIMD(a, b *uint16, n int) float64
