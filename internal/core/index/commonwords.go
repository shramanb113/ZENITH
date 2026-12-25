package index

import "strings"

// WithoutCommonWords returns query without the words that at least share of the
// documents contain, such as the product's name in its own manual. Such a word
// says nothing about which document answers the query. The query is returned
// unchanged when it has no such word, or when nothing else would be left.
func (e *Engine) WithoutCommonWords(query string, share float64) string {
	et, ok := e.analyzer.(exactTokenizer)
	if !ok || len(query) > MaxQueryBytes {
		return query
	}
	e.mu.RLock()
	defer e.mu.RUnlock()

	var kept []string
	dropped, terms := false, 0
	for _, word := range strings.Fields(query) {
		tokens := et.TokenizeExact(word)
		common := len(tokens) > 0
		for _, t := range tokens {
			common = common && e.bm25.Share(t) >= share
		}
		if common {
			dropped = true
			continue
		}
		kept = append(kept, word)
		terms += len(tokens)
	}
	if !dropped || terms == 0 {
		return query
	}
	return strings.Join(kept, " ")
}
