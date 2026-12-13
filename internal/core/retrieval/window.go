package retrieval

import "strings"

// Span is one window of a text: its words joined by single spaces, and the
// half-open [Start, End) range of word positions (in strings.Fields order) it
// was cut from.
type Span struct {
	Text       string
	Start, End int
}

// Window cuts text into overlapping windows of up to size words, each starting
// size-overlap words after the previous one. Every file format shares this one
// rule, so a page of a PDF and a scanned page of OCR text are chunked
// identically. A size < 1 is treated as 1; an overlap outside [0, size) is
// treated as 0.
func Window(text string, size, overlap int) []Span {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	if size < 1 {
		size = 1
	}
	if overlap < 0 || overlap >= size {
		overlap = 0
	}
	var out []Span
	for i := 0; i < len(words); {
		end := i + size
		if end > len(words) {
			end = len(words)
		}
		out = append(out, Span{Text: strings.Join(words[i:end], " "), Start: i, End: end})
		if end == len(words) {
			break
		}
		i += size - overlap
	}
	return out
}
