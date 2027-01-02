package pdf

import (
	"strings"
	"testing"
)

func decodeWith(t *testing.T, font, shown string, extra ...string) string {
	t.Helper()
	r := read(t, onePage("BT /F1 10 Tf "+shown+" Tj ET", "/F1 5 0 R", append([]string{font}, extra...)...))
	s, err := r.Page(1).GetPlainText(nil)
	if err != nil {
		t.Fatalf("%s: %v", font, err)
	}
	return strings.TrimPrefix(s, "\n")
}

func TestFontEncodings(t *testing.T) {
	for _, c := range []struct{ name, font, shown, want string }{
		{"win ansi", "<< /Encoding /WinAnsiEncoding >>", "<93 41 94>", "“A”"},
		{"mac roman", "<< /Encoding /MacRomanEncoding >>", "<8A>", "ä"},
		{"pdf doc", "<< >>", "<41 80>", "A•"},
		{"unknown name", "<< /Encoding /Nonsense >>", "(raw)", "raw"},
		{"unexpected kind", "<< /Encoding 3 >>", "(raw)", "raw"},
		{"differences", "<< /Encoding << /Differences [65 /bullet /emdash 90 /nosuchglyph] >> >>", "(ABCZ)", "•—CZ"},
	} {
		if got := decodeWith(t, c.font, c.shown); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func cmapStream(body string) string {
	return stm("", []byte("/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n"+body+
		"\nendcmap CMapName currentdict /CMap defineresource pop end end"))
}

func TestToUnicodeCMap(t *testing.T) {
	cmap := cmapStream("1 begincodespacerange <00> <7f> endcodespacerange\n" +
		"1 beginbfchar <01> <0048> endbfchar\n" +
		"3 beginbfrange <10> <12> <0061> <20> <21> [<0078> <0079>] <30> <31> 5 endbfrange")
	// 01 is a char, 10..12 a counted range, 20..21 an array, 30 a bad target,
	// 40 unmapped, 90 outside every code space.
	got := decodeWith(t, "<< /Encoding /Identity-H /ToUnicode 6 0 R >>", "<01 10 12 20 21 30 40 90>", cmap)
	if want := "Hacxy\ufffd\ufffd\ufffd"; got != want {
		t.Errorf("decoded %q, want %q", got, want)
	}
	// With no Encoding entry the ToUnicode map is used too.
	if got := decodeWith(t, "<< /ToUnicode 6 0 R >>", "<01>", cmap); got != "H" {
		t.Errorf("no encoding: %q", got)
	}
}

func TestBrokenCMapFallsBack(t *testing.T) {
	for name, body := range map[string]string{
		"no begin":  "endcodespacerange",
		"bad range": "1 begincodespacerange <00> <0000> endcodespacerange",
	} {
		// begincodespacerange leaves n unset in the first case.
		cmap := stm("", []byte(body))
		if got := decodeWith(t, "<< /ToUnicode 6 0 R >>", "(ok)", cmap); got != "ok" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestInterpretDictionaries(t *testing.T) {
	// A name defined in an open dictionary is replaced by its value when used.
	r := read(t, onePage("2 dict begin /greeting (hi) def 7 (no key) def BT greeting Tj ET currentdict pop 1 pop end", ""))
	s, err := r.Page(1).GetPlainText(nil)
	if err != nil || strings.TrimSpace(s) != "hi" {
		t.Errorf("text = %q, %v", s, err)
	}
	for _, bad := range []string{"currentdict", "1 begin", "end", "/a 1 def"} {
		r := read(t, onePage(bad, ""))
		if _, err := r.Page(1).GetPlainText(nil); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestIsSameSentence(t *testing.T) {
	a := Text{Font: "F", FontSize: 10, Y: 100, S: "a"}
	if !IsSameSentence(a, a) {
		t.Error("same run")
	}
	for _, b := range []Text{{Font: "G", FontSize: 10, Y: 100}, {Font: "F", FontSize: 12, Y: 100}, {Font: "F", FontSize: 10, Y: 80}} {
		if IsSameSentence(a, b) {
			t.Errorf("%+v counts as the same sentence", b)
		}
	}
}
