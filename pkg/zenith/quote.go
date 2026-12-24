package zenith

import (
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// quoteExactly turns passages that were cut to length, which come back with
// their words joined by single spaces, into the exact slice of the stored text,
// so that code keeps its lines, and narrows their position attributes to that
// slice. whole holds each hit's text from before the cut, by id.
func quoteExactly(hits []retrieval.Hit, whole map[string]string) {
	for i, h := range hits {
		full, ok := whole[h.ID]
		if !ok || h.Text == full {
			continue
		}
		start, end, ok := wordRun(full, strings.Fields(h.Text))
		if !ok {
			continue
		}
		hits[i].Text = full[start:end]
		if attrInt(h.Attrs, "_line") == 0 {
			continue
		}
		// The attributes may be shared with the index.
		a := maps.Clone(h.Attrs)
		line := attrInt(a, "_line") + strings.Count(full[:start], "\n")
		a["_line"], a["_line_end"] = float64(line), float64(line+strings.Count(full[start:end], "\n"))
		if _, ok := a["_start"]; ok {
			from := attrInt(a, "_start")
			a["_start"], a["_end"] = float64(from+start), float64(from+end)
		}
		hits[i].Attrs = a
	}
}

// wordRun finds the first place where text holds words one after another, as
// strings.Fields would split it, and returns the byte range they cover.
func wordRun(text string, words []string) (start, end int, ok bool) {
	if len(words) == 0 {
		return 0, 0, false
	}
	var spans [][2]int
	from := -1
	for i, r := range text {
		if unicode.IsSpace(r) {
			if from >= 0 {
				spans = append(spans, [2]int{from, i})
				from = -1
			}
		} else if from < 0 {
			from = i
		}
	}
	if from >= 0 {
		spans = append(spans, [2]int{from, len(text)})
	}
	at := slices.IndexFunc(spans, func(s [2]int) bool { return text[s[0]:s[1]] == words[0] })
	for ; at >= 0 && at+len(words) <= len(spans); at++ {
		if slices.EqualFunc(spans[at:at+len(words)], words, func(s [2]int, w string) bool { return text[s[0]:s[1]] == w }) {
			start, end = spans[at][0], spans[at+len(words)-1][1]
			return start, end, utf8.ValidString(text[start:end])
		}
	}
	return 0, 0, false
}
