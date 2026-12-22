package chunkid

import "testing"

func TestStringAndParseRoundTrip(t *testing.T) {
	for id, ref := range map[string]Ref{
		"manual#p3#c1":     {Doc: "manual", Page: 3, Index: 1},
		"manual#p3#img2":   {Doc: "manual", Page: 3, Index: 2, Kind: "img"},
		"scan.png#ocr#c1":  {Doc: "scan.png", Index: 1, Kind: "ocr"},
		"manual#ocr3#c1":   {Doc: "manual", Page: 3, Index: 1, Kind: "ocr"},
		"notes.md#c4":      {Doc: "notes.md", Index: 4},
		"a#p1#c2#c4":       {Doc: "a#p1#c2", Index: 4},
		`C:\docs\a.go#c0`:  {Doc: `C:\docs\a.go`, Index: 0},
		"issue #12#p2#c10": {Doc: "issue #12", Page: 2, Index: 10},
	} {
		got, ok := Parse(id)
		if !ok || got != ref {
			t.Errorf("Parse(%q) = %+v %v, want %+v", id, got, ok, ref)
		}
		if s := ref.String(); s != id {
			t.Errorf("%+v.String() = %q, want %q", ref, s, id)
		}
	}
}

// The older indexers separated with "||" and appended the chunk's box.
func TestParseLegacyForm(t *testing.T) {
	got, ok := Parse("report.pdf||p3||c1||text||10.00,20.00,400.00,15.00")
	if !ok || got != (Ref{Doc: "report.pdf", Page: 3, Index: 1}) {
		t.Fatalf("legacy = %+v %v", got, ok)
	}
}

func TestParseRejectsOrdinaryIDs(t *testing.T) {
	for _, id := range []string{"", "plain", "issue#c", "guide#chapter", "c#sharp", "x#p3", "#c1", "a#c1x", "a#img1", "a||b"} {
		if ref, ok := Parse(id); ok {
			t.Errorf("Parse(%q) = %+v, want not a chunk id", id, ref)
		}
	}
}
