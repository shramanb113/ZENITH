package retrieval

import "strings"

// Sentence groups are the pieces of a passage that get a vector of their own,
// so that one sentence about a question inside a passage on other things can
// still be found. Vectors are stored without the text of their group: the
// grouping is a fixed function of the passage.

// GroupVersion names the grouping rule. It is stored beside the vectors, and
// vectors made under another version are ignored until the text is indexed
// again. Change it whenever SentenceGroups or SentenceSpans cuts differently.
const GroupVersion = 1

// groupWords is how long neighbouring sentences are joined into one group.
const groupWords = 40

// SentenceGroups cuts text into groups of neighbouring sentences of up to
// groupWords words, words separated by one space. It returns nil when there
// are fewer than two, since one group says nothing the passage does not.
func SentenceGroups(text string) []string {
	spans := SentenceGroupSpans(text)
	if spans == nil {
		return nil
	}
	fields := strings.Fields(text)
	out := make([]string, len(spans))
	for i, s := range spans {
		out[i] = strings.Join(fields[s[0]:s[1]], " ")
	}
	return out
}

// SentenceGroupSpans is SentenceGroups as half-open ranges of word indexes,
// words being strings.Fields(text).
func SentenceGroupSpans(text string) [][2]int {
	var out [][2]int
	from, to := 0, 0
	for _, s := range SentenceSpans(text) {
		if to > from && s[1]-from > groupWords {
			out = append(out, [2]int{from, to})
			from = s[0]
		}
		to = s[1]
	}
	if to > from {
		out = append(out, [2]int{from, to})
	}
	if len(out) < 2 {
		return nil
	}
	return out
}
