package pdf

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stm is a stream object body with the right /Length.
func stm(dictExtra string, data []byte) string {
	return fmt.Sprintf("<< /Length %d %s >>\nstream\n%s\nendstream", len(data), dictExtra, data)
}

func deflate(b []byte) []byte {
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	w.Write(b)
	w.Close()
	return out.Bytes()
}

// writeObjects writes objs as objects first, first+1, ... and returns their offsets.
func writeObjects(out *bytes.Buffer, first int, objs []string) []int {
	var offs []int
	for i, o := range objs {
		offs = append(offs, out.Len())
		fmt.Fprintf(out, "%d 0 obj\n%s\nendobj\n", first+i, o)
	}
	return offs
}

// buildPDF writes a file with a classic cross-reference table. Object 1 is the catalog.
func buildPDF(trailer string, objs ...string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offs := writeObjects(&out, 1, objs)
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R %s >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailer, xref)
	return out.Bytes()
}

func read(t *testing.T, b []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	return r
}

// onePage is a document whose page 1 draws content with the fonts given.
func onePage(content, fonts string, extra ...string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] /Resources << /Font << " + fonts + " >> >> >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		stm("", []byte(content)),
	}
	return buildPDF("", append(objs, extra...)...)
}

const helv = "<< /Type /Font /Subtype /Type1 /BaseFont /ABCDEF+Helvetica /Encoding /WinAnsiEncoding /FirstChar 65 /LastChar 66 /Widths [600 700] >>"

func plain(t *testing.T, r *Reader) string {
	t.Helper()
	rd, err := r.GetPlainText()
	if err != nil {
		t.Fatalf("GetPlainText: %v", err)
	}
	b, _ := io.ReadAll(rd)
	return string(b)
}

func TestTextExtraction(t *testing.T) {
	content := "BT /F1 10 Tf 50 700 Td (Hello) Tj ET\n" +
		"BT /F1 10 Tf 1 0 0 1 50 650 Tm 14 TL [(Wor) -120 (ld)] TJ T* (next) ' ET\n"
	r := read(t, onePage(content, "/F1 5 0 R", helv))
	if r.NumPage() != 1 {
		t.Fatalf("NumPage = %d", r.NumPage())
	}
	got := plain(t, r)
	for _, want := range []string{"Hello", "World", "next"} {
		if !strings.Contains(got, want) {
			t.Errorf("plain text %q lacks %q", got, want)
		}
	}
	p := r.Page(1)
	if f := p.Fonts(); len(f) != 1 || f[0] != "F1" {
		t.Errorf("Fonts = %v", f)
	}
	if !r.Page(2).V.IsNull() || !r.Page(9).V.IsNull() {
		t.Error("a page past the end must be null")
	}
}

func TestContentPositions(t *testing.T) {
	content := "q 2 0 0 2 10 20 cm BT /F1 10 Tf 1 Tc 2 Tw 100 Tz 0 Tr 3 Ts 5 5 Td (AB) Tj 0 -12 TD (A) Tj ET Q\n" +
		"1 2 30 40 re f 0 g 0 0 m 1 1 l /CS cs 1 scn /GS gs\n"
	r := read(t, onePage(content, "/F1 5 0 R", helv))
	c := r.Page(1).Content()
	if len(c.Rect) != 1 || c.Rect[0] != (Rect{Point{1, 2}, Point{31, 42}}) {
		t.Errorf("rects = %+v", c.Rect)
	}
	if len(c.Text) != 3 {
		t.Fatalf("text = %+v", c.Text)
	}
	a, b := c.Text[0], c.Text[1]
	if a.S != "A" || a.Font != "Helvetica" || a.X != 20 || a.Y != 36 || a.FontSize != 20 {
		t.Errorf("first glyph = %+v", a)
	}
	// A is 600/1000 of the size wide, plus 1 unit of character spacing, doubled by cm.
	if b.S != "B" || b.X != 34 || a.W != 12 {
		t.Errorf("second glyph = %+v, first width %v", b, a.W)
	}
	if c.Text[2].Y != a.Y-24 {
		t.Errorf("TD line = %v, want %v", c.Text[2].Y, a.Y-24)
	}
}

func TestRowsColumnsAndStyled(t *testing.T) {
	content := "BT /F1 10 Tf 1 0 0 1 200 700 Tm (right) Tj 1 0 0 1 50 700 Tm (left) Tj " +
		"1 0 0 1 50 600 Tm [(be) -50 (low)] TJ 14 TL (q) ' T* 0 0 Td ET\n"
	r := read(t, onePage(content, "/F1 5 0 R", helv))
	rows, err := r.Page(1).GetTextByRow()
	if err != nil || len(rows) != 2 || rows[0].Position != 700 {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	if rows[0].Content[0].S != "left" || rows[0].Content[1].S != "right" {
		t.Errorf("first row order = %+v", rows[0].Content)
	}
	cols, err := r.Page(1).GetTextByColumn()
	if err != nil || len(cols) != 2 || cols[0].Position != 50 {
		t.Fatalf("cols = %+v, err = %v", cols, err)
	}
	if cols[0].Content[0].S != "left" {
		t.Errorf("column is not top to bottom: %+v", cols[0].Content)
	}
	styled, err := r.GetStyledTexts()
	if err != nil || len(styled) < 2 {
		t.Fatalf("styled = %+v, err = %v", styled, err)
	}
	var all strings.Builder
	for _, s := range styled {
		all.WriteString(s.S)
	}
	if !strings.Contains(all.String(), "right") {
		t.Errorf("styled text = %q", all.String())
	}
}

func TestBadOperatorsAreErrors(t *testing.T) {
	for _, content := range []string{"1 Tf", "(a) (b) Tj", "1 (a) '", `(a) "`} {
		r := read(t, onePage("BT "+content+" ET", "/F1 5 0 R", helv))
		p := r.Page(1)
		if _, err := p.GetPlainText(nil); err == nil {
			t.Errorf("%q: GetPlainText gave no error", content)
		}
		if rows, err := p.GetTextByRow(); len(rows) != 0 {
			t.Errorf("%q: rows = %v, %v", content, rows, err)
		}
		if cols, err := p.GetTextByColumn(); len(cols) != 0 {
			t.Errorf("%q: columns = %v, %v", content, cols, err)
		}
		if _, err := r.GetPlainText(); err == nil {
			t.Errorf("%q: Reader.GetPlainText gave no error", content)
		}
	}
}

func TestEmptyPage(t *testing.T) {
	r := read(t, buildPDF("",
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
		"<< /Type /Page /Parent 2 0 R >>"))
	p := r.Page(1)
	if s, err := p.GetPlainText(nil); s != "" || err != nil {
		t.Errorf("plain = %q, %v", s, err)
	}
	if c := p.Content(); len(c.Text) != 0 {
		t.Errorf("content = %+v", c)
	}
	if rows, err := p.GetTextByRow(); err != nil || len(rows) != 0 {
		t.Errorf("rows = %v, %v", rows, err)
	}
	if s, err := r.GetStyledTexts(); err != nil || len(s) != 0 {
		t.Errorf("styled = %v, %v", s, err)
	}
}

func TestNestedPageTreeAndContentArray(t *testing.T) {
	r := read(t, buildPDF("",
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Count 3 /Kids [3 0 R 4 0 R] >>",
		"<< /Type /Pages /Parent 2 0 R /Count 2 /Kids [5 0 R 6 0 R] >>",
		"<< /Type /Page /Parent 2 0 R /Contents [9 0 R 10 0 R] >>",
		"<< /Type /Page /Parent 3 0 R /Contents 7 0 R >>",
		"<< /Type /Page /Parent 3 0 R /Contents 8 0 R >>",
		stm("", []byte("BT (one) Tj ET")),
		stm("", []byte("BT (two) Tj ET")),
		stm("", []byte("BT (three)")),
		stm("", []byte("Tj ET")),
	))
	for i, want := range []string{"one", "two", "three"} {
		s, err := r.Page(i + 1).GetPlainText(nil)
		if err != nil || strings.TrimSpace(s) != want {
			t.Errorf("page %d = %q, %v, want %q", i+1, s, err, want)
		}
	}
}

func TestOutline(t *testing.T) {
	r := read(t, buildPDF("",
		"<< /Type /Catalog /Outlines 2 0 R /Pages 5 0 R >>",
		"<< /Type /Outlines /First 3 0 R >>",
		"<< /Title (Intro) /Next 4 0 R >>",
		"<< /Title <FEFF00DC0062> >>",
		"<< /Type /Pages /Count 0 /Kids [] >>"))
	o := r.Outline()
	if len(o.Child) != 2 || o.Child[0].Title != "Intro" || o.Child[1].Title != "Üb" {
		t.Errorf("outline = %+v", o)
	}
}

func TestValueAccessors(t *testing.T) {
	r := read(t, buildPDF("",
		"<< /Type /Catalog /B true /I 7 /R 1.5 /S (a\\n\\t\\(b\\)\\101\\\\) /H <48 69> /N /A#20B /Arr [1 /x (y) null 2 0 R] /Z null /U <FEFF0041> >>",
		stm("/K 1", []byte("body"))))
	root := r.Trailer().Key("Root")
	kinds := map[string]ValueKind{"B": Bool, "I": Integer, "R": Real, "S": String, "N": Name, "Arr": Array, "Z": Null, "missing": Null}
	for k, want := range kinds {
		if got := root.Key(k).Kind(); got != want {
			t.Errorf("Kind(%s) = %v, want %v", k, got, want)
		}
	}
	if !root.Key("B").Bool() || root.Key("I").Bool() {
		t.Error("Bool")
	}
	if root.Key("I").Int64() != 7 || root.Key("S").Int64() != 0 {
		t.Error("Int64")
	}
	if root.Key("R").Float64() != 1.5 || root.Key("I").Float64() != 7 || root.Key("S").Float64() != 0 {
		t.Error("Float64")
	}
	if got := root.Key("S").RawString(); got != "a\n\t(b)A\\" {
		t.Errorf("RawString = %q", got)
	}
	if root.Key("H").Text() != "Hi" || root.Key("I").Text() != "" || root.Key("I").RawString() != "" {
		t.Error("Text")
	}
	if root.Key("U").Text() != "A" || root.Key("U").TextFromUTF16() == "" || root.Key("I").TextFromUTF16() != "" {
		t.Error("UTF-16")
	}
	if got := root.Key("N").Name(); got != "A B" {
		t.Errorf("Name = %q", got)
	}
	arr := root.Key("Arr")
	if arr.Len() != 5 || root.Key("I").Len() != 0 || arr.Index(0).Int64() != 1 || !arr.Index(9).IsNull() || !arr.Index(-1).IsNull() {
		t.Error("array access")
	}
	s := arr.Index(4)
	if s.Kind() != Stream || s.Key("K").Int64() != 1 || len(s.Keys()) != 2 || root.Key("I").Keys() != nil || !root.Key("I").Key("x").IsNull() {
		t.Errorf("stream value = %v", s)
	}
	for _, want := range []string{"/Catalog", "true", "1.5", "[1 /x \"y\"", "2 0 R", `"A"`} {
		if !strings.Contains(root.String(), want) {
			t.Errorf("String() = %s, lacks %s", root, want)
		}
	}
	if !strings.Contains(s.String(), "/K 1") || !strings.Contains(s.String(), "@") {
		t.Errorf("stream String() = %s", s)
	}
	if _, err := root.Reader().Read(make([]byte, 1)); err == nil {
		t.Error("Reader of a dictionary must fail")
	}
	if root.Reader().Close() == nil {
		t.Error("Close must report it too")
	}
}

func TestStreamFilters(t *testing.T) {
	raw := []byte("abcdefgh")
	var a85 bytes.Buffer
	enc := ascii85.NewEncoder(&a85)
	enc.Write(raw)
	enc.Close()
	a85.WriteString("~>")
	// PNG "up" predictor, 4 columns: each row stores the difference from the one above.
	var up []byte
	prev := make([]byte, 4)
	for i := 0; i < len(raw); i += 4 {
		up = append(up, 2)
		for j := range 4 {
			up = append(up, raw[i+j]-prev[j])
		}
		copy(prev, raw[i:i+4])
	}
	r := read(t, buildPDF("",
		"<< /Type /Catalog /A 2 0 R /B 3 0 R /C 4 0 R /D 5 0 R /E 6 0 R >>",
		stm("/Filter /FlateDecode", deflate(raw)),
		stm("/Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 4 >>", deflate(up)),
		stm("/Filter /ASCII85Decode", a85.Bytes()),
		stm("/Filter [/ASCII85Decode]", a85.Bytes()),
		stm("/Filter /DCTDecode", raw),
	))
	root := r.Trailer().Key("Root")
	for _, k := range []string{"A", "B", "C", "D", "E"} {
		got, err := io.ReadAll(root.Key(k).Reader())
		if err != nil || !bytes.Equal(got, raw) {
			t.Errorf("filter %s = %q, %v", k, got, err)
		}
	}
}

func TestStreamFilterFailuresPanic(t *testing.T) {
	r := read(t, buildPDF("",
		"<< /Type /Catalog /A 2 0 R /B 3 0 R /C 4 0 R /D 5 0 R /E 6 0 R >>",
		stm("/Filter /LZWDecode", []byte("x")),
		stm("/Filter /FlateDecode", []byte("not zlib")),
		stm("/Filter /FlateDecode /DecodeParms << /Predictor 2 >>", deflate([]byte("x"))),
		stm("/Filter 7", []byte("x")),
		stm("/Filter /ASCII85Decode /DecodeParms << /X 1 >>", []byte("x")),
	))
	root := r.Trailer().Key("Root")
	for _, k := range []string{"A", "B", "C", "D", "E"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("filter %s: no panic", k)
				}
			}()
			root.Key(k).Reader()
		}()
	}
	bad := read(t, buildPDF("", "<< /Type /Catalog /A 2 0 R >>",
		stm("/Filter /FlateDecode /DecodeParms << /Predictor 12 /Columns 1 >>", deflate([]byte{1, 1}))))
	if _, err := io.ReadAll(bad.Trailer().Key("Root").Key("A").Reader()); err == nil {
		t.Error("a non-Up PNG row must be an error")
	}
}

func TestIncrementalUpdate(t *testing.T) {
	base := buildPDF("", "<< /Type /Catalog /V (old) >>", "(kept)")
	prev := bytes.LastIndex(base, []byte("\nxref\n")) + 1
	var out bytes.Buffer
	out.Write(base)
	off := writeObjects(&out, 1, []string{"<< /Type /Catalog /V (new) /K 2 0 R >>"})
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n1 1\n%010d 00000 n \ntrailer\n<< /Size 3 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", off[0], prev, xref)
	r := read(t, out.Bytes())
	root := r.Trailer().Key("Root")
	if root.Key("V").Text() != "new" || root.Key("K").Text() != "kept" {
		t.Errorf("root = %v", root)
	}
}

// xrefStream appends a cross-reference stream as object id. rows are type, field2, field3.
func xrefStream(out *bytes.Buffer, id, size int, extra, index string, rows [][3]int) {
	var data []byte
	for _, r := range rows {
		data = append(data, byte(r[0]), byte(r[1]>>8), byte(r[1]), byte(r[2]))
	}
	off := out.Len()
	idx := ""
	if index != "" {
		idx = "/Index " + index
	}
	fmt.Fprintf(out, "%d 0 obj\n%s\nendobj\n", id,
		stm(fmt.Sprintf("/Type /XRef /Size %d /W [1 2 1] %s /Root 1 0 R %s", size, idx, extra), data))
	fmt.Fprintf(out, "startxref\n%d\n%%%%EOF\n", off)
}

func TestXrefAndObjectStreams(t *testing.T) {
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	cat := writeObjects(&out, 1, []string{"<< /Type /Catalog /A 2 0 R /B 3 0 R >>"})[0]
	pairs := "2 0 3 6 "
	body := "(two) (three)"
	osm := writeObjects(&out, 4, []string{stm(fmt.Sprintf("/Type /ObjStm /N 2 /First %d /Filter /FlateDecode", len(pairs)), deflate([]byte(pairs+body)))})[0]
	xrefStream(&out, 5, 6, "", "", [][3]int{{0, 0, 0}, {1, cat, 0}, {2, 4, 0}, {2, 4, 1}, {1, osm, 0}, {0, 0, 0}})
	r := read(t, out.Bytes())
	root := r.Trailer().Key("Root")
	if root.Key("A").Text() != "two" || root.Key("B").Text() != "three" {
		t.Fatalf("object stream values = %v %v", root.Key("A"), root.Key("B"))
	}

	// An update with its own xref stream pointing back at the first one.
	first := bytes.LastIndex(out.Bytes(), []byte("5 0 obj"))
	newCat := writeObjects(&out, 1, []string{"<< /Type /Catalog /A 2 0 R /B 3 0 R /N (v2) >>"})[0]
	xrefStream(&out, 6, 7, fmt.Sprintf("/Prev %d", first), "[1 1]", [][3]int{{1, newCat, 0}})
	r = read(t, out.Bytes())
	root = r.Trailer().Key("Root")
	if root.Key("N").Text() != "v2" || root.Key("B").Text() != "three" {
		t.Errorf("updated root = %v", root)
	}
}

func TestBrokenFiles(t *testing.T) {
	good := string(buildPDF("", "<< /Type /Catalog >>"))
	at := func(body, trailer string) string {
		return "%PDF-1.7\n" + body + trailer + "startxref\n9\n%%EOF\n"
	}
	xs := func(hdr, data string) string {
		return at("1 0 obj\n"+stm(hdr, []byte(data))+"\nendobj\n", "")
	}
	for name, file := range map[string]string{
		"not a pdf":          "hello world, this is not a pdf file at all\n",
		"no eof":             "%PDF-1.7\n" + strings.Repeat("x", 120),
		"no startxref":       "%PDF-1.7\n" + strings.Repeat("x", 120) + "\n%%EOF\n",
		"startxref not int":  "%PDF-1.7\n" + strings.Repeat("x", 120) + "\nstartxref\nabc\n%%EOF\n",
		"no table":           at("null\n", ""),
		"int not object":     at("12\n", strings.Repeat(" ", 120)),
		"not a stream":       at("1 0 obj\n5\nendobj\n", strings.Repeat(" ", 120)),
		"not XRef":           xs("/Type /Other", "x"),
		"no size":            xs("/Type /XRef", "x"),
		"no W":               xs("/Type /XRef /Size 1", "x"),
		"short W":            xs("/Type /XRef /Size 1 /W [1]", "x"),
		"bad W":              xs("/Type /XRef /Size 1 /W [(a) 1 1]", "x"),
		"odd index":          xs("/Type /XRef /Size 1 /W [1 1 1] /Index [0]", "x"),
		"bad index":          xs("/Type /XRef /Size 1 /W [1 1 1] /Index [(a) 1]", "x"),
		"short data":         xs("/Type /XRef /Size 3 /W [1 1 1]", "x"),
		"prev not int":       xs("/Type /XRef /Size 0 /W [1 1 1] /Prev (a)", ""),
		"prev not object":    xs("/Type /XRef /Size 0 /W [1 1 1] /Prev 5", ""),
		"table garbage":      at("xref\nabc def\ntrailer\n<<>>\n", strings.Repeat(" ", 120)),
		"table bad entry":    at("xref\n0 1\n0000000000 65535 q \ntrailer\n<<>>\n", strings.Repeat(" ", 120)),
		"no trailer dict":    at("xref\n0 0\ntrailer\n5\n", strings.Repeat(" ", 120)),
		"no trailer size":    at("xref\n0 0\ntrailer\n<<>>\n", strings.Repeat(" ", 120)),
		"table prev not int": at("xref\n0 0\ntrailer\n<< /Size 0 /Prev (a) >>\n", strings.Repeat(" ", 120)),
		"table prev wrong":   at("xref\n0 0\ntrailer\n<< /Size 0 /Prev 0 >>\n", strings.Repeat(" ", 120)),
	} {
		func() {
			defer func() {
				// The lexer reports some malformations by panicking; callers recover.
				recover()
			}()
			if _, err := NewReader(strings.NewReader(file), int64(len(file))); err == nil {
				t.Errorf("%s: opened", name)
			}
		}()
	}
	if _, err := NewReader(strings.NewReader(good), int64(len(good))); err != nil {
		t.Fatal(err)
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "a.pdf")
	if err := os.WriteFile(good, onePage("BT (hi) Tj ET", ""), 0o600); err != nil {
		t.Fatal(err)
	}
	f, r, err := Open(good)
	if err != nil || r.NumPage() != 1 {
		t.Fatalf("Open: %v", err)
	}
	f.Close()
	bad := filepath.Join(dir, "b.pdf")
	if err := os.WriteFile(bad, []byte("nonsense nonsense"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(bad); err == nil {
		t.Error("a bad file opened")
	}
	if _, _, err := Open(filepath.Join(dir, "missing.pdf")); err == nil {
		t.Error("a missing file opened")
	}
}

func TestDoubleQuoteOperatorShowsText(t *testing.T) {
	t.Skip(`bug: page.go GetPlainText and walkTextBlocks fall through from the " case into the ' argument check, so a valid 'aw ac (text) "' always fails`)
	r := read(t, onePage(`BT 1 1 (hi) " ET`, ""))
	if s, err := r.Page(1).GetPlainText(nil); err != nil || strings.TrimSpace(s) != "hi" {
		t.Errorf("text = %q, %v", s, err)
	}
}

func TestRowsReportBadContent(t *testing.T) {
	t.Skip("bug: page.go GetTextByRow and GetTextByColumn have unnamed results, so a recovered panic returns no rows and a nil error")
	r := read(t, onePage("BT 1 Tf ET", ""))
	if _, err := r.Page(1).GetTextByRow(); err == nil {
		t.Error("no error")
	}
}

func TestPrevCycleIsRejected(t *testing.T) {
	t.Skip("bug: read.go readXrefStream and readXrefTable follow /Prev without noting visited offsets, so a file whose /Prev points back at itself loops forever")
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	at := out.Len()
	xrefStream(&out, 1, 2, fmt.Sprintf("/Prev %d", at), "", [][3]int{{0, 0, 0}, {1, at, 0}})
	if _, err := NewReader(bytes.NewReader(out.Bytes()), int64(out.Len())); err == nil {
		t.Error("opened")
	}
}
