package retrieval

import (
	"regexp"
	"strings"
)

// minSentenceWords is the size below which a piece says too little to be judged
// alone and is joined to a neighbour.
const minSentenceWords = 8

// listItem matches a line that starts a list item or a heading.
var listItem = regexp.MustCompile(`^\s*([-*+]\s|\d+[.)]\s|#+\s)`)

// Sentences cuts text into pieces small enough to be judged one by one. A piece
// ends after ". ! ?" followed by white space, at a blank line, and at the end of
// a line of code or of a list. A piece under 8 words is joined to the next one
// (the last to the one before), and one over maxWords words is cut into equal
// parts. Every piece is a slice of text, in order. maxWords <= 0 means no limit.
func Sentences(text string, maxWords int) []string {
	spans := wordSpans(text)
	if len(spans) == 0 {
		return nil
	}
	// Each piece is a half-open range of words.
	var pieces [][2]int
	start := 0
	for i := range spans {
		if i == len(spans)-1 || boundary(text, spans[i], spans[i+1]) {
			// A short piece stays open and takes in the next one.
			if i+1-start >= minSentenceWords {
				pieces, start = append(pieces, [2]int{start, i + 1}), i+1
			}
		}
	}
	if start < len(spans) {
		if len(pieces) == 0 {
			pieces = append(pieces, [2]int{start, len(spans)})
		} else {
			pieces[len(pieces)-1][1] = len(spans)
		}
	}
	var out []string
	for _, p := range pieces {
		n, parts := p[1]-p[0], 1
		if maxWords > 0 {
			parts = (n + maxWords - 1) / maxWords
		}
		for i := 0; i < parts; i++ {
			from, to := p[0]+i*n/parts, p[0]+(i+1)*n/parts
			out = append(out, text[spans[from][0]:spans[to-1][1]])
		}
	}
	return out
}

// boundary reports whether a piece ends between the neighbouring words w and
// next.
func boundary(text string, w, next [2]int) bool {
	switch text[w[1]-1] {
	case '.', '!', '?':
		return true
	}
	gap := text[w[1]:next[0]]
	newlines := strings.Count(gap, "\n")
	if newlines != 1 {
		return newlines > 1
	}
	// One line break: wrapped prose goes on, code and lists do not.
	switch text[w[1]-1] {
	case '{', '}', ';':
		return true
	}
	indent := gap[strings.LastIndexByte(gap, '\n')+1:]
	line := text[strings.LastIndexByte(text[:w[1]], '\n')+1 : w[1]]
	if indent != "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
		return true
	}
	rest := text[next[0]:]
	if end := strings.IndexByte(rest, '\n'); end >= 0 {
		rest = rest[:end]
	}
	return listItem.MatchString(rest) || strings.HasPrefix(rest, "}")
}
