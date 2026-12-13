package retrieval

import (
	"strings"
	"unicode"
)

// stemKey reduces a word to a comparison key: lower case, edges stripped of
// punctuation, and only the first 6 letters of long words, so "refund",
// "refunds" and "refunded" meet. It is deliberately crude: a query word and a
// text word only have to agree on their stem here, the ranked search has
// already chosen the document.
func stemKey(w string) string {
	w = strings.ToLower(strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }))
	r := []rune(w)
	if len(r) > 6 {
		r = r[:6]
	}
	return string(r)
}

// BestPassage returns the window of at most words words of text that covers the
// most distinct words of query, earliest window on a tie. Text that already
// fits is returned unchanged; when no query word occurs, the opening window is
// returned. words <= 0 disables extraction.
func BestPassage(text, query string, words int) string {
	text = strings.TrimSpace(text)
	if words <= 0 {
		return text
	}
	fields := strings.Fields(text)
	if len(fields) <= words {
		return text
	}
	want := map[string]int{}
	for _, q := range strings.Fields(query) {
		if k := stemKey(q); len([]rune(k)) >= 3 {
			if _, ok := want[k]; !ok {
				want[k] = len(want)
			}
		}
	}
	if len(want) == 0 {
		return strings.Join(fields[:words], " ")
	}

	keys := make([]int, len(fields)) // query-term index of each word, or -1
	for i, f := range fields {
		if idx, ok := want[stemKey(f)]; ok {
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
	for start := 1; start+words <= len(fields); start++ {
		drop(start - 1)
		add(start + words - 1)
		switch {
		case distinct > best:
			best, first, last = distinct, start, start
		case distinct == best && start == last+1:
			last = start
		}
	}
	bestStart := (first + last) / 2
	return strings.Join(fields[bestStart:bestStart+words], " ")
}
