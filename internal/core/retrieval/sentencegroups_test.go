package retrieval

import (
	"reflect"
	"strings"
	"testing"
)

// sentence returns a sentence of n words, the first being name.
func sentence(name string, n int) string {
	return name + strings.Repeat(" word", n-2) + " end."
}

func TestSentenceGroups(t *testing.T) {
	a, b, c, d := sentence("A", 15), sentence("B", 15), sentence("C", 15), sentence("D", 15)
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		{"empty", "", nil},
		{"one sentence", a, nil},
		{"one group of two sentences", a + " " + b, nil},
		{"neighbours joined up to the limit", a + " " + b + " " + c + " " + d, []string{a + " " + b, c + " " + d}},
		{"last group may be short", a + " " + b + " " + c, []string{a + " " + b, c}},
		{"exactly at the limit stays together", sentence("A", 20) + " " + sentence("B", 20) + " " + c,
			[]string{sentence("A", 20) + " " + sentence("B", 20), c}},
		{"white space is normalised", a + "\n\n" + b + "\t " + c, []string{a + " " + b, c}},
	} {
		if got := SentenceGroups(tc.text); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: SentenceGroups = %q, want %q", tc.name, got, tc.want)
		}
	}
}
