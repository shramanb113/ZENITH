package ann

import (
	"sync"

	"github.com/x448/float16"
)

// Dot products over float16 vectors. Every implementation adds in the same
// order, so a score has the same bits on every CPU and architecture: element i
// goes to lane i%16 for the whole blocks of 16, the lanes are then summed as
// blockSum does, and the remaining tail is added one by one. Each product of
// two values of at most float32 precision is exact in float64, so fused and
// unfused multiply-add agree too.

var (
	lutOnce sync.Once
	lut     [65536]float32
)

func initLUT() {
	for i := range lut {
		lut[i] = float16.Frombits(uint16(i)).Float32()
	}
}

// DotF32F16 returns dot(q, v) where v is stored as float16 bits, without
// allocating a float32 copy of v. It returns 0 if the lengths differ.
func DotF32F16(q []float32, v []uint16) float64 {
	if len(q) != len(v) || len(q) == 0 {
		return 0
	}
	lutOnce.Do(initLUT)
	var dot float64
	n := len(q) &^ 15
	if n > 0 {
		if useSIMD {
			dot = dotF32F16SIMD(&q[0], &v[0], n)
		} else {
			dot = dotF32F16Go(q[:n], v[:n])
		}
	}
	for i := n; i < len(q); i++ {
		dot += float64(q[i]) * float64(lut[v[i]])
	}
	return dot
}

func dotF16F16(a, b []uint16) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	lutOnce.Do(initLUT)
	var dot float64
	n := len(a) &^ 15
	if n > 0 {
		if useSIMD {
			dot = dotF16F16SIMD(&a[0], &b[0], n)
		} else {
			dot = dotF16F16Go(a[:n], b[:n])
		}
	}
	for i := n; i < len(a); i++ {
		dot += float64(lut[a[i]]) * float64(lut[b[i]])
	}
	return dot
}

// blockSum reduces the 16 lanes, given as four runs of 4.
func blockSum(l *[4][4]float64) float64 {
	var r [4]float64
	for k := range r {
		r[k] = (l[0][k] + l[1][k]) + (l[2][k] + l[3][k])
	}
	return (r[0] + r[2]) + (r[1] + r[3])
}

// dotF32F16Go needs len(q) == len(v), a multiple of 16. It walks the vectors
// once per run of 4 lanes so that the accumulators stay in registers.
func dotF32F16Go(q []float32, v []uint16) float64 {
	v = v[:len(q)]
	var l [4][4]float64
	for run := range l {
		var a0, a1, a2, a3 float64
		for i := run * 4; i+3 < len(q); i += 16 {
			a0 += float64(q[i]) * float64(lut[v[i]])
			a1 += float64(q[i+1]) * float64(lut[v[i+1]])
			a2 += float64(q[i+2]) * float64(lut[v[i+2]])
			a3 += float64(q[i+3]) * float64(lut[v[i+3]])
		}
		l[run] = [4]float64{a0, a1, a2, a3}
	}
	return blockSum(&l)
}

func dotF16F16Go(a, b []uint16) float64 {
	b = b[:len(a)]
	var l [4][4]float64
	for run := range l {
		var s0, s1, s2, s3 float64
		for i := run * 4; i+3 < len(a); i += 16 {
			s0 += float64(lut[a[i]]) * float64(lut[b[i]])
			s1 += float64(lut[a[i+1]]) * float64(lut[b[i+1]])
			s2 += float64(lut[a[i+2]]) * float64(lut[b[i+2]])
			s3 += float64(lut[a[i+3]]) * float64(lut[b[i+3]])
		}
		l[run] = [4]float64{s0, s1, s2, s3}
	}
	return blockSum(&l)
}
