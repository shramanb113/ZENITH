package retrieval

import (
	"strings"
	"testing"
)

func TestSentenceSpans(t *testing.T) {
	text := "The shed roof leaks again after rain. We should call someone about it soon.\n\n" +
		"Short one. The spare key hangs on a hook under the stairs!"
	spans := SentenceSpans(text)
	fields := strings.Fields(text)
	var got []string
	for _, s := range spans {
		got = append(got, strings.Join(fields[s[0]:s[1]], " "))
	}
	want := []string{
		"The shed roof leaks again after rain.",
		"We should call someone about it soon.",
		// "Short one." is under the minimum and joins the next sentence.
		"Short one. The spare key hangs on a hook under the stairs!",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	// Every word in exactly one piece, in order.
	next := 0
	for _, s := range spans {
		if s[0] != next || s[1] <= s[0] {
			t.Fatalf("spans not contiguous: %v", spans)
		}
		next = s[1]
	}
	if next != len(fields) {
		t.Fatalf("spans cover %d of %d words", next, len(fields))
	}
}

func TestSentenceSpans_LongPieceIsCut(t *testing.T) {
	text := strings.Repeat("word ", 100)
	spans := SentenceSpans(text)
	if len(spans) != 3 {
		t.Fatalf("100 words without a stop: %d pieces, want 3", len(spans))
	}
	for _, s := range spans {
		if s[1]-s[0] > maxSentenceWords {
			t.Fatalf("piece of %d words", s[1]-s[0])
		}
	}
	if SentenceSpans("   ") != nil {
		t.Fatal("blank text has pieces")
	}
}

func TestWindowAround(t *testing.T) {
	fields := strings.Fields("a b c d e f g h i j")
	cases := []struct {
		span  [2]int
		words int
		want  string
	}{
		{[2]int{4, 6}, 4, "d e f g"},  // centred
		{[2]int{0, 1}, 4, "a b c d"},  // clamped at the start
		{[2]int{9, 10}, 4, "g h i j"}, // clamped at the end
		{[2]int{2, 9}, 3, "c d e"},    // longer than the window: its opening
		{[2]int{2, 3}, 20, "a b c d e f g h i j"},
	}
	for _, c := range cases {
		if got := WindowAround(fields, c.span, c.words); got != c.want {
			t.Errorf("WindowAround(%v, %d) = %q, want %q", c.span, c.words, got, c.want)
		}
	}
}
