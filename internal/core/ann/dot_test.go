package ann

import (
	"fmt"
	"math"
	"math/rand"
	"testing"

	"github.com/x448/float16"
)

// refDot is the plain sequential dot product, the independent reference. It
// also returns the sum of |products|, which bounds the rounding error of any
// summation order.
func refDot(q []float32, v []uint16) (sum, abs float64) {
	for i := range q {
		p := float64(q[i]) * float64(float16.Frombits(v[i]).Float32())
		sum += p
		abs += math.Abs(p)
	}
	return sum, abs
}

// checkClose allows n*2^-52*sum|p|: the standard bound for two float64
// summation orders of the same n exact products.
func checkClose(t *testing.T, what string, got, want, abs float64, n int) {
	t.Helper()
	switch {
	case math.IsNaN(want):
		if !math.IsNaN(got) {
			t.Errorf("%s: got %v, want NaN", what, got)
		}
	case math.IsInf(want, 0):
		if got != want {
			t.Errorf("%s: got %v, want %v", what, got, want)
		}
	case math.IsNaN(got):
		t.Errorf("%s: got NaN, want %v", what, want)
	case math.Abs(got-want) > float64(n)*0x1p-52*abs:
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func sameBits(a, b float64) bool {
	return math.Float64bits(a) == math.Float64bits(b) || (math.IsNaN(a) && math.IsNaN(b))
}

// withoutSIMD runs f on the pure Go kernels.
func withoutSIMD(f func()) {
	old := useSIMD
	useSIMD = false
	defer func() { useSIMD = old }()
	f()
}

func randDotPair(rng *rand.Rand, n int) ([]float32, []uint16) {
	q := make([]float32, n)
	v := make([]uint16, n)
	for i := range q {
		q[i] = float32(rng.NormFloat64())
		v[i] = float16.Fromfloat32(float32(rng.NormFloat64())).Bits()
	}
	return q, v
}

// checkDot compares both kernels, SIMD against pure Go (bit for bit) and
// against the reference.
func checkDot(t *testing.T, what string, q []float32, v, w []uint16) {
	t.Helper()
	got := DotF32F16(q, v)
	got16 := dotF16F16(w, v)
	var pure, pure16 float64
	withoutSIMD(func() { pure, pure16 = DotF32F16(q, v), dotF16F16(w, v) })
	if !sameBits(got, pure) {
		t.Errorf("%s: f32f16 simd %v != go %v", what, got, pure)
	}
	if !sameBits(got16, pure16) {
		t.Errorf("%s: f16f16 simd %v != go %v", what, got16, pure16)
	}
	want, abs := refDot(q, v)
	checkClose(t, what+": f32f16", got, want, abs, len(q))
	wf := make([]float32, len(w))
	for i := range w {
		wf[i] = float16.Frombits(w[i]).Float32()
	}
	want, abs = refDot(wf, v)
	checkClose(t, what+": f16f16", got16, want, abs, len(q))
}

func TestDotLengthsAndOffsets(t *testing.T) {
	t.Logf("simd: %v", useSIMD)
	rng := rand.New(rand.NewSource(7))
	lengths := []int{384, 383, 385, 512, 768, 1023, 1024, 4099}
	for n := 0; n <= 70; n++ {
		lengths = append(lengths, n)
	}
	for _, n := range lengths {
		for off := 0; off < 8; off++ {
			q, v := randDotPair(rng, n+off)
			_, w := randDotPair(rng, n+off)
			checkDot(t, fmt.Sprintf("n=%d off=%d", n, off), q[off:], v[off:], w[off:])
		}
	}
}

// The score must not depend on where the slices sit, or two copies of one
// document would stop tying.
func TestDotAlignmentIndependent(t *testing.T) {
	q, v := randDotPair(rand.New(rand.NewSource(8)), 387)
	want := DotF32F16(q, v)
	for off := 1; off < 32; off++ {
		qb := make([]float32, len(q)+off)
		vb := make([]uint16, len(v)+off)
		copy(qb[off:], q)
		copy(vb[off:], v)
		if got := DotF32F16(qb[off:], vb[off:]); !sameBits(got, want) {
			t.Fatalf("offset %d: %v != %v", off, got, want)
		}
	}
}

func TestDotSpecialValues(t *testing.T) {
	// +0, -0, smallest and largest subnormal, smallest normal, 1, max, +Inf,
	// -Inf, quiet NaN, signalling NaN.
	halves := []uint16{0, 0x8000, 0x0001, 0x03ff, 0x0400, 0x3c00, 0x7bff, 0xfbff, 0x7c00, 0xfc00, 0x7e00, 0x7c01}
	floats := []float32{0, float32(math.Copysign(0, -1)), math.SmallestNonzeroFloat32, 1, -1,
		math.MaxFloat32, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN())}
	rng := rand.New(rand.NewSource(9))
	for _, n := range []int{1, 15, 16, 17, 33, 384} {
		for _, pos := range []int{0, n / 2, n - 1} {
			for _, h := range halves {
				q, v := randDotPair(rng, n)
				_, w := randDotPair(rng, n)
				v[pos] = h
				checkDot(t, fmt.Sprintf("n=%d pos=%d half=%#04x", n, pos, h), q, v, w)
			}
			for _, f := range floats {
				q, v := randDotPair(rng, n)
				q[pos] = f
				checkDot(t, fmt.Sprintf("n=%d pos=%d float=%v", n, pos, f), q, v, v)
			}
		}
	}
}

// Every float16 bit pattern must decode as the pure Go table does.
func TestDotEveryHalf(t *testing.T) {
	q := make([]float32, 16)
	v := make([]uint16, 16)
	for i := 0; i < 1<<16; i++ {
		lane := i % 16
		q[lane], v[lane] = 1, uint16(i)
		got := DotF32F16(q, v)
		var pure float64
		withoutSIMD(func() { pure = DotF32F16(q, v) })
		if !sameBits(got, pure) {
			t.Fatalf("half %#04x: simd %v != go %v", i, got, pure)
		}
		q[lane], v[lane] = 0, 0
	}
}

// Graph and results, ties included, are the same with and without SIMD.
func TestSearchSameWithAndWithoutSIMD(t *testing.T) {
	const dim = 100
	rng := rand.New(rand.NewSource(10))
	var vecs [][]uint16
	var queries [][]float32
	for i := 0; i < 600; i++ {
		_, v := randDotPair(rng, dim)
		vecs = append(vecs, v, append([]uint16(nil), v...)) // exact ties
	}
	for i := 0; i < 30; i++ {
		q, _ := randDotPair(rng, dim)
		queries = append(queries, q)
	}
	run := func() (out []string) {
		x := New(16, 100)
		for i, v := range vecs {
			f := make([]float32, dim)
			for j := range v {
				f[j] = float16.Frombits(v[j]).Float32()
			}
			x.Insert(uint64(i), f, v)
		}
		for _, q := range queries {
			out = append(out, fmt.Sprint(x.Search(q, 20, 80, nil)))
		}
		return out
	}
	got := run()
	var want []string
	withoutSIMD(func() { want = run() })
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("query %d: %s != %s", i, got[i], want[i])
		}
	}
}

var dotSink float64

func benchDot(b *testing.B, f func(q []float32, v, w []uint16) float64) {
	for _, n := range []int{384, 768} {
		// 20k vectors, so the data does not all sit in the L1 cache.
		const docs = 20000
		rng := rand.New(rand.NewSource(11))
		q, w := randDotPair(rng, n)
		_, data := randDotPair(rng, n*docs)
		for _, simd := range []bool{false, true} {
			if simd && !useSIMD {
				continue
			}
			b.Run(fmt.Sprintf("n=%d/simd=%v", n, simd), func(b *testing.B) {
				old := useSIMD
				useSIMD = simd
				defer func() { useSIMD = old }()
				for i := 0; i < b.N; i++ {
					at := (i % docs) * n
					dotSink = f(q, data[at:at+n], w)
				}
			})
		}
	}
}

// scalar is the loop DotF32F16 replaced, kept as the "before" number.
func BenchmarkDotF32F16Scalar(b *testing.B) {
	lutOnce.Do(initLUT)
	benchDot(b, func(q []float32, v, _ []uint16) float64 {
		var dot float64
		for i := 0; i+3 < len(q); i += 4 {
			dot += float64(q[i])*float64(lut[v[i]]) +
				float64(q[i+1])*float64(lut[v[i+1]]) +
				float64(q[i+2])*float64(lut[v[i+2]]) +
				float64(q[i+3])*float64(lut[v[i+3]])
		}
		return dot
	})
}

func BenchmarkDotF32F16(b *testing.B) {
	benchDot(b, func(q []float32, v, _ []uint16) float64 { return DotF32F16(q, v) })
}

func BenchmarkDotF16F16(b *testing.B) {
	benchDot(b, func(_ []float32, v, w []uint16) float64 { return dotF16F16(w, v) })
}
