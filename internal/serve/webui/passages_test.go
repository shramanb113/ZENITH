package webui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMarker(t *testing.T) {
	s := New(Config{})
	marked := func(query, text string) string {
		var b, whole strings.Builder
		for _, seg := range s.marker(query)(text) {
			whole.WriteString(seg.Text)
			if seg.Hit {
				b.WriteString("[" + seg.Text + "]")
			} else {
				b.WriteString(seg.Text)
			}
		}
		if whole.String() != text {
			t.Errorf("segments give %q, not the text %q", whole.String(), text)
		}
		return b.String()
	}
	for _, c := range [][3]string{
		{"refunding", "Refunds are refunded.", "[Refunds] are [refunded]."},
		{"the", "the end", "the end"},
		{"refnd", "A refund.", "A [refund]."},
		// A word the passage has exactly marks no near ones.
		{"cart", "cart care", "[cart] care"},
		{"café", "Le café ünd", "Le [café] ünd"},
		{"parse config", "func parseConfig()", "func [parse][Config]()"},
		{"", "anything", "anything"},
		{"x", "", ""},
	} {
		if got := marked(c[0], c[1]); got != c[2] {
			t.Errorf("%q in %q: %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestOneMistake(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"refnd", "refund", true}, {"refund", "refnd", true}, {"refunf", "refund", true},
		{"refudn", "refund", true}, {"refund", "refunds", true}, {"refund", "refund", true},
		{"refund", "remind", false}, {"refund", "refundable", false}, {"abcd", "abdce", false},
		{"cat", "cut", false}, {"cat", "cart", false}, {"ship", "shop", true},
	} {
		if got := oneMistake(c.a, c.b); got != c.want {
			t.Errorf("oneMistake(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestShortName(t *testing.T) {
	root := filepath.Join(string(filepath.Separator)+"home", "me", "notes")
	file := filepath.Join(root, "sub", "a.md")
	if got := shortName(file, map[string]any{"_root": root}); got != "notes/sub/a.md" {
		t.Errorf("under its root: %q", got)
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := shortName(abs, nil); got != "a.md" {
		t.Errorf("no root: %q", got)
	}
	if got := shortName(abs, map[string]any{"_root": filepath.Join(abs, "x", "y")}); got != "a.md" {
		t.Errorf("outside its root: %q", got)
	}
	if got := shortName("ticket-42", nil); got != "ticket-42" {
		t.Errorf("a document id: %q", got)
	}
}

func TestLocation(t *testing.T) {
	for _, c := range []struct {
		attrs map[string]any
		want  string
	}{
		{nil, ""},
		{map[string]any{"_page": 3, "_line": 1}, "page 3"},
		{map[string]any{"_page": float64(2)}, "page 2"},
		{map[string]any{"_line": int64(4), "_line_end": int64(9)}, "lines 4–9"},
		{map[string]any{"_line": 4, "_line_end": 4}, "line 4"},
		{map[string]any{"_line": "4"}, ""},
	} {
		if got := location(c.attrs); got != c.want {
			t.Errorf("%v: %q, want %q", c.attrs, got, c.want)
		}
	}
}

func TestSmallFormats(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Microsecond: "<1 ms", 12 * time.Millisecond: "12 ms", 1500 * time.Millisecond: "1.5 s",
	} {
		if got := duration(d); got != want {
			t.Errorf("duration(%v) = %q", d, got)
		}
	}
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q", n, got)
		}
	}
	if plural(1, "file") != "1 file" || plural(0, "file") != "0 files" {
		t.Error("plural")
	}
	if !isCode("A.GO") || isCode("notes.md") || isCode("ticket") {
		t.Error("isCode")
	}
	for name, want := range map[string]string{
		"My Notes": "my-notes", "__init": "init", "ünï": "n", "...": "folder", "con": "folder",
		strings.Repeat("a", 80): strings.Repeat("a", 63), "v1.2_final": "v1-2_final",
	} {
		if got := collectionName(filepath.Join("x", name)); got != want {
			t.Errorf("collectionName(%q) = %q, want %q", name, got, want)
		}
	}
}

// Whatever is indexed, the highlighted runs are the passage, unchanged.
func FuzzMarker(f *testing.F) {
	f.Add("refund policy", "Refunds are accepted.")
	f.Add("HTTPServer", "func NewHTTPServer() {}\r\n\tनमस्ते 東京")
	f.Add("a", "\xff\xfe broken")
	s := New(Config{})
	f.Fuzz(func(t *testing.T, query, text string) {
		var whole strings.Builder
		for _, seg := range s.marker(query)(text) {
			whole.WriteString(seg.Text)
		}
		if want := string([]rune(text)); whole.String() != want {
			t.Errorf("got %q, want %q", whole.String(), want)
		}
	})
}
