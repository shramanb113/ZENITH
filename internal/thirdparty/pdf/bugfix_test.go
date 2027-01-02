package pdf

import (
	"bytes"
	"crypto/md5"
	"crypto/rc4"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fxStream is a stream object body with the right /Length.
func fxStream(dict, data string) string {
	return fmt.Sprintf("<< /Length %d %s >>\nstream\n%s\nendstream", len(data), dict, data)
}

// fxPDF writes objs as objects 1, 2, ... with a classic cross-reference table.
func fxPDF(trailer string, objs ...string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	var offs []int
	for i, o := range objs {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R %s >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailer, xref)
	return out.Bytes()
}

func fxPage(content string, extra ...string) []byte {
	return fxPDF("", append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		fxStream("", content),
	}, extra...)...)
}

// fxXrefStream is a file that is one cross-reference stream. Each row is four
// bytes: type, two bytes of offset or stream number, one of generation or index.
func fxXrefStream(objs []string, dict func(at int) string, rows func(offs []int, at int) []byte) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	var offs []int
	for _, o := range objs {
		offs = append(offs, out.Len())
		out.WriteString(o)
	}
	at := out.Len()
	fmt.Fprintf(&out, "9 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n",
		fxStream("/Type /XRef /Root 1 0 R "+dict(at), string(rows(offs, at))), at)
	return out.Bytes()
}

func fxOpen(b []byte) (*Reader, error) { return NewReader(bytes.NewReader(b), int64(len(b))) }

// fxEnds runs f, which must return or panic within a few seconds, and reports
// what it panicked with.
func fxEnds(t *testing.T, f func()) (panicked any) {
	t.Helper()
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		f()
	}()
	select {
	case p := <-done:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("did not return")
		return nil
	}
}

func TestFixXrefPrevCycle(t *testing.T) {
	stream := fxXrefStream(nil,
		func(at int) string { return fmt.Sprintf("/Size 1 /W [1 2 1] /Prev %d", at) },
		func([]int, int) []byte { return []byte{0, 0, 0, 0} })
	var table bytes.Buffer
	table.WriteString("%PDF-1.7\n")
	at := table.Len()
	fmt.Fprintf(&table, "xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 1 /Prev %d >>\n%s\nstartxref\n%d\n%%%%EOF\n", at, strings.Repeat(" ", 100), at)
	for name, file := range map[string][]byte{"stream": stream, "table": table.Bytes()} {
		t.Run(name, func(t *testing.T) {
			var err error
			fxEnds(t, func() { _, err = fxOpen(file) })
			if err == nil || !strings.Contains(err.Error(), "Prev") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestFixPageTreeCycle(t *testing.T) {
	r, err := fxOpen(fxPDF("",
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [2 0 R] >>"))
	if err != nil {
		t.Fatal(err)
	}
	fxEnds(t, func() {
		if !r.Page(1).V.IsNull() {
			t.Error("found a page")
		}
	})
}

func TestFixParentCycle(t *testing.T) {
	r, err := fxOpen(fxPDF("",
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 3 0 R >>"))
	if err != nil {
		t.Fatal(err)
	}
	fxEnds(t, func() { r.Page(1).Fonts() })
}

func TestFixHugePageCount(t *testing.T) {
	r, err := fxOpen(fxPDF("",
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1000000000000 /Kids [] >>"))
	if err != nil {
		t.Fatal(err)
	}
	if n := r.NumPage(); n > 3 {
		t.Errorf("NumPage = %d in a file of two objects", n)
	}
}

func TestFixOutlineCycle(t *testing.T) {
	for name, item := range map[string]string{"next": "<< /Next 3 0 R >>", "first": "<< /First 3 0 R >>"} {
		t.Run(name, func(t *testing.T) {
			r, err := fxOpen(fxPDF("",
				"<< /Type /Catalog /Outlines 2 0 R >>",
				"<< /First 3 0 R >>",
				item))
			if err != nil {
				t.Fatal(err)
			}
			fxEnds(t, func() { r.Outline() })
		})
	}
}

func TestFixObjectStreamLoops(t *testing.T) {
	// Object 1 is the catalog; its /A is object 2, compressed in stream 3.
	build := func(stm3 string, row3 [4]byte) []byte {
		return fxXrefStream(
			[]string{"1 0 obj\n<< /A 2 0 R >>\nendobj\n", "3 0 obj\n" + stm3 + "\nendobj\n"},
			func(int) string { return "/Size 5 /W [1 2 1]" },
			func(offs []int, _ int) []byte {
				rows := []byte{0, 0, 0, 0, 1, 0, byte(offs[0]), 0, 2, 0, 3, 0}
				if row3 == ([4]byte{}) {
					row3 = [4]byte{1, 0, byte(offs[1]), 0}
				}
				return append(append(rows, row3[:]...), 0, 0, 0, 0)
			})
	}
	for name, file := range map[string][]byte{
		"stream inside itself":     build("null", [4]byte{2, 0, 3, 0}),
		"header inside the stream": build(fxStream("/Type /ObjStm /N 2 0 R /First 4", "2 0 7"), [4]byte{}),
		"extends itself":           build(fxStream("/Type /ObjStm /N 0 /First 4 /Extends 3 0 R", ""), [4]byte{}),
		"huge N":                   build(fxStream("/Type /ObjStm /N 1000000000000 /First 4", "8 0 7"), [4]byte{}),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := fxOpen(file)
			if err != nil {
				t.Fatal(err)
			}
			if fxEnds(t, func() { r.Trailer().Key("Root").Key("A") }) == nil {
				t.Error("no error")
			}
		})
	}
}

func TestFixXrefStreamZeroWidth(t *testing.T) {
	file := fxXrefStream(nil,
		func(int) string { return "/Size 1 /W [0 0 0] /Index [0 2000000]" },
		func([]int, int) []byte { return nil })
	if _, err := fxOpen(file); err == nil {
		t.Error("opened")
	}
}

// Content streams that end early or nest without end.
func TestFixBrokenContent(t *testing.T) {
	for name, content := range map[string]string{
		"open array": "BT [ (a)",
		"open hex":   "BT <41",
		"deep array": strings.Repeat("[", 100000),
		"deep dict":  strings.Repeat("<< /a ", 100000),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := fxOpen(fxPage(content))
			if err != nil {
				t.Fatal(err)
			}
			var textErr error
			fxEnds(t, func() { _, textErr = r.Page(1).GetPlainText(nil) })
			if textErr == nil {
				t.Error("no error")
			}
		})
	}
}

func TestFixCmapCount(t *testing.T) {
	for _, op := range []string{"bfchar", "bfrange"} {
		r, err := fxOpen(fxPDF("",
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
			"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << /Font << /F 5 0 R >> >> >>",
			fxStream("", "BT /F 1 Tf (a) Tj ET"),
			"<< /Type /Font /ToUnicode 6 0 R >>",
			fxStream("", "3000000 begin"+op+" end"+op)))
		if err != nil {
			t.Fatal(err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		r.Page(1).GetPlainText(nil)
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 50<<20 {
			t.Errorf("%s: allocated %d MB for a count with no operands", op, n>>20)
		}
	}
}

func TestFix40BitObjectKey(t *testing.T) {
	// Standard handler V=1 R=2, empty password, written from PDF 32000-1 7.6.
	pad := passwordPad
	o := bytes.Repeat([]byte{'O'}, 32)
	id := []byte("0123456789abcdef")
	h := md5.New()
	h.Write(pad)
	h.Write(o)
	h.Write([]byte{0xfc, 0xff, 0xff, 0xff})
	h.Write(id)
	key := h.Sum(nil)[:5]
	seal := func(key, b []byte) []byte {
		c, _ := rc4.NewCipher(key)
		out := make([]byte, len(b))
		c.XORKeyStream(out, b)
		return out
	}
	objKey := md5.Sum(append(bytes.Clone(key), 1, 0, 0, 0, 0))
	r, err := fxOpen(fxPDF(fmt.Sprintf("/Encrypt 2 0 R /ID [<%x> <%x>]", id, id),
		fmt.Sprintf("<< /Type /Catalog /S <%x> >>", seal(objKey[:10], []byte("secret string"))),
		fmt.Sprintf("<< /Filter /Standard /V 1 /R 2 /P -4 /O <%x> /U <%x> >>", o, seal(key, pad))))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Trailer().Key("Root").Key("S").RawString(); got != "secret string" {
		t.Errorf("string = %q", got)
	}
}

func TestFixDoubleQuoteOperator(t *testing.T) {
	r, err := fxOpen(fxPage(`BT 1 1 (hi) " ET`))
	if err != nil {
		t.Fatal(err)
	}
	p := r.Page(1)
	if s, err := p.GetPlainText(nil); err != nil || strings.TrimSpace(s) != "hi" {
		t.Errorf("text = %q, %v", s, err)
	}
	rows, err := p.GetTextByRow()
	if err != nil || len(rows) != 1 || rows[0].Content[0].S != "hi" {
		t.Errorf("rows = %v, %v", rows, err)
	}
}

func TestFixRowsAndColumnsReportErrors(t *testing.T) {
	r, err := fxOpen(fxPage("BT 1 Tf ET"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Page(1).GetTextByRow(); err == nil {
		t.Error("rows: no error")
	}
	if _, err := r.Page(1).GetTextByColumn(); err == nil {
		t.Error("columns: no error")
	}
}

// ' and " start a new line, so the words around them must not run together.
func TestFixQuoteOperatorsBreakTheLine(t *testing.T) {
	for content, want := range map[string]string{
		`BT 20 TL (first) Tj 0 0 (second) " ET`: "\nfirst\nsecond",
		`BT 20 TL (first) Tj (second) ' ET`:     "\nfirst\nsecond",
		`BT (first) ' ET`:                       "\nfirst",
		`(first) '`:                             "first",
	} {
		r, err := fxOpen(fxPage(content))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := r.Page(1).GetPlainText(nil); err != nil || got != want {
			t.Errorf("%s: text = %q, %v, want %q", content, got, err, want)
		}
	}
}
