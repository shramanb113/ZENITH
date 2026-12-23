package retrieval

// CapPerSource keeps the first n hits of each Source, in the order given. n of
// zero or less keeps every hit. The input slice is not modified.
func CapPerSource(hits []Hit, n int) []Hit {
	if n <= 0 {
		return hits
	}
	kept := make(map[string]int)
	out := make([]Hit, 0, len(hits))
	for _, h := range hits {
		if kept[h.Source] == n {
			continue
		}
		kept[h.Source]++
		out = append(out, h)
	}
	return out
}
