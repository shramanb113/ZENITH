package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"runtime"
	"testing"
)

// /Index may list objects past /Size; reading them must not run off the table.
func TestFixXrefStreamIndexPastSize(t *testing.T) {
	file := fxXrefStream(
		[]string{"1 0 obj\n<< /A 3 0 R >>\nendobj\n", "3 0 obj\n(kept)\nendobj\n"},
		func(int) string { return "/Size 1 /W [1 2 1] /Index [0 4]" },
		func(offs []int, _ int) []byte {
			return []byte{0, 0, 0, 0, 1, 0, byte(offs[0]), 0, 0, 0, 0, 0, 1, 0, byte(offs[1]), 0}
		})
	var r *Reader
	var err error
	if p := fxEnds(t, func() { r, err = fxOpen(file) }); p != nil || err != nil {
		t.Fatalf("panic = %v, err = %v", p, err)
	}
	if got := r.Trailer().Key("Root").Key("A").Text(); got != "kept" {
		t.Errorf("A = %q", got)
	}
}

// A few bytes must not make the reader reserve memory for numbers they name.
func TestFixXrefMemory(t *testing.T) {
	stream := func(dict string) []byte {
		return fxXrefStream(nil, func(int) string { return dict },
			func([]int, int) []byte { return []byte{0, 0, 0, 0} })
	}
	table := func(head, size string) []byte {
		var out bytes.Buffer
		out.WriteString("%PDF-1.7\n")
		at := out.Len()
		fmt.Fprintf(&out, "xref\n%s\n0000000009 00000 n \ntrailer\n<< /Size %s >>\n%100s\nstartxref\n%d\n%%%%EOF\n", head, size, "", at)
		return out.Bytes()
	}
	for name, c := range map[string]struct {
		file []byte
		bad  bool // must be refused, by error or panic
	}{
		"stream Size":          {stream("/Size 30000000 /W [1 2 1] /Index [0 1]"), false},
		"stream negative Size": {stream("/Size -1 /W [1 2 1]"), true},
		"stream Index start":   {stream("/Size 1 /W [1 2 1] /Index [30000000 1]"), true},
		"stream Index below 0": {stream("/Size 1 /W [1 2 1] /Index [-5 1]"), true},
		"stream W":             {stream("/Size 1 /W [1 200000000 1]"), true},
		"stream Columns": {fxXrefStream(nil,
			func(int) string {
				return "/Size 1 /W [1 2 1] /Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 200000000 >>"
			},
			func([]int, int) []byte {
				var z bytes.Buffer
				w := zlib.NewWriter(&z)
				w.Write([]byte{2, 0, 0, 0, 0})
				w.Close()
				return z.Bytes()
			}), true},
		"table start":         {table("30000000 1", "1"), true},
		"table negative Size": {table("0 1", "-1"), true},
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			var err error
			runtime.ReadMemStats(&before)
			p := fxEnds(t, func() { _, err = fxOpen(c.file) })
			runtime.ReadMemStats(&after)
			if n := after.TotalAlloc - before.TotalAlloc; n > 50<<20 {
				t.Errorf("allocated %d MB", n>>20)
			}
			if c.bad && p == nil && err == nil {
				t.Error("opened")
			}
		})
	}
}
