package retrieval

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Sentence pieces: shorter ones say too little to be judged alone and join the
// next; longer ones (a run-on line, a table) are cut into equal parts.
const (
	minSentenceWords = 6
	maxSentenceWords = 40
)

// SentenceSpans cuts text into sentence-sized pieces and returns each as a
// half-open range of word indexes, words being strings.Fields(text). A piece
// ends after a word ending in ". ! ?" (closing quotes and brackets allowed) and
// at a blank line. Every word belongs to exactly one piece, in order.
func SentenceSpans(text string) [][2]int {
	type word struct{ from, to int } // byte offsets
	var words []word
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		if unicode.IsSpace(r) {
			i += n
			continue
		}
		j := i
		for j < len(text) {
			r, n := utf8.DecodeRuneInString(text[j:])
			if unicode.IsSpace(r) {
				break
			}
			j += n
		}
		words = append(words, word{i, j})
		i = j
	}
	if len(words) == 0 {
		return nil
	}
	ends := func(k int) bool {
		if k == len(words)-1 {
			return true
		}
		w := strings.TrimRight(text[words[k].from:words[k].to], `"')]}`+"”’")
		if strings.HasSuffix(w, ".") || strings.HasSuffix(w, "!") || strings.HasSuffix(w, "?") {
			return true
		}
		return strings.Count(text[words[k].to:words[k+1].from], "\n") > 1
	}
	var pieces [][2]int
	start := 0
	for k := range words {
		if ends(k) && k+1-start >= minSentenceWords {
			pieces, start = append(pieces, [2]int{start, k + 1}), k+1
		}
	}
	if start < len(words) {
		if len(pieces) == 0 {
			pieces = append(pieces, [2]int{start, len(words)})
		} else {
			pieces[len(pieces)-1][1] = len(words)
		}
	}
	var out [][2]int
	for _, p := range pieces {
		n := p[1] - p[0]
		parts := (n + maxSentenceWords - 1) / maxSentenceWords
		for i := 0; i < parts; i++ {
			out = append(out, [2]int{p[0] + i*n/parts, p[0] + (i+1)*n/parts})
		}
	}
	return out
}

// WindowAround returns the window of at most words words of fields that is
// centred on the word range span. A span longer than the window keeps its
// opening words.
func WindowAround(fields []string, span [2]int, words int) string {
	if words <= 0 || len(fields) <= words {
		return strings.Join(fields, " ")
	}
	start := span[0]
	if n := span[1] - span[0]; n < words {
		start -= (words - n) / 2
	}
	start = max(0, min(start, len(fields)-words))
	return strings.Join(fields[start:start+words], " ")
}
