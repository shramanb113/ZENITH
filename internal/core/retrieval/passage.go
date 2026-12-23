package retrieval

import (
	"strings"
	"unicode"

	"github.com/shramanb113/ZENITH/internal/core/analysis"
)

func trimWord(w string) string {
	return strings.ToLower(strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }))
}

// stemKey reduces a word to a comparison key: lower case, edges stripped of
// punctuation, and only the first 6 letters of long words, so "refund",
// "refunds" and "refunded" meet. It is deliberately crude: a query word and a
// text word only have to agree on their stem here, the ranked search has
// already chosen the document.
func stemKey(w string) string {
	r := []rune(trimWord(w))
	if len(r) > 6 {
		r = r[:6]
	}
	return string(r)
}

// BestPassage returns the window of at most words words of text that covers the
// most distinct words of query, stop words aside, earliest window on a tie. The
// window is a slice of text, so line breaks and indentation stay. Text that
// already fits is returned unchanged; when no query word occurs, the opening
// window is returned. words <= 0 disables extraction.
func BestPassage(text, query string, words int) string {
	text = strings.TrimSpace(text)
	if words <= 0 {
		return text
	}
	spans := wordSpans(text)
	if len(spans) <= words {
		return text
	}
	window := func(start int) string { return text[spans[start][0]:spans[start+words-1][1]] }
	want := map[string]int{}
	for _, q := range strings.Fields(query) {
		if k := stemKey(q); len([]rune(k)) >= 3 && !analysis.IsStopWord(trimWord(q)) {
			if _, ok := want[k]; !ok {
				want[k] = len(want)
			}
		}
	}
	if len(want) == 0 {
		return window(0)
	}

	keys := make([]int, len(spans)) // query-term index of each word, or -1
	for i, sp := range spans {
		if idx, ok := want[stemKey(text[sp[0]:sp[1]])]; ok {
			keys[i] = idx
		} else {
			keys[i] = -1
		}
	}
	count := make([]int, len(want))
	distinct := 0
	add := func(i int) {
		if k := keys[i]; k >= 0 {
			if count[k] == 0 {
				distinct++
			}
			count[k]++
		}
	}
	drop := func(i int) {
		if k := keys[i]; k >= 0 {
			count[k]--
			if count[k] == 0 {
				distinct--
			}
		}
	}
	for i := 0; i < words; i++ {
		add(i)
	}
	// Every window in the first run of equally good windows covers the same
	// query words; the middle one keeps the words around them, so the sentence
	// that holds the match is not cut off at the edge.
	best, first, last := distinct, 0, 0
	for start := 1; start+words <= len(spans); start++ {
		drop(start - 1)
		add(start + words - 1)
		switch {
		case distinct > best:
			best, first, last = distinct, start, start
		case distinct == best && start == last+1:
			last = start
		}
	}
	if best == 0 {
		return window(0)
	}
	return window((first + last) / 2)
}

// PassageAround returns the window of at most words words of text with
// sentence, a slice of text, in its middle. A window shorter than the sentence
// starts where the sentence does. Text that already fits is returned unchanged,
// as is any text when words <= 0; "" means text does not hold the sentence.
func PassageAround(text, sentence string, words int) string {
	text = strings.TrimSpace(text)
	spans := wordSpans(text)
	if words <= 0 || len(spans) <= words {
		return text
	}
	at := strings.Index(text, sentence)
	if at < 0 || sentence == "" {
		return ""
	}
	first, n := 0, 0
	for first < len(spans) && spans[first][1] <= at {
		first++
	}
	for first+n < len(spans) && spans[first+n][0] < at+len(sentence) {
		n++
	}
	start := first - max(words-n, 0)/2
	start = max(0, min(start, len(spans)-words))
	return text[spans[start][0]:spans[start+words-1][1]]
}

// wordSpans returns the byte range of every whitespace-separated word of s, the
// words strings.Fields would return.
func wordSpans(s string) [][2]int {
	var out [][2]int
	start := -1
	for i, r := range s {
		switch {
		case unicode.IsSpace(r):
			if start >= 0 {
				out = append(out, [2]int{start, i})
				start = -1
			}
		case start < 0:
			start = i
		}
	}
	if start >= 0 {
		out = append(out, [2]int{start, len(s)})
	}
	return out
}
