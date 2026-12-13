package analysis

// Transpositions returns every distinct string made by swapping one pair of
// adjacent letters of s (letters are runes, so multi-byte characters swap as
// units). Swapping two equal letters changes nothing and is skipped.
//
// A swapped pair is the most common typing slip, yet plain Levenshtein counts
// it as two edits, so a short word with a one-edit allowance would never be
// corrected ("fomr" -> "form"). Looking up these few variants directly fixes
// that without touching the edit-distance metric the BK-tree depends on.
func Transpositions(s string) []string {
	r := []rune(s)
	if len(r) < 2 {
		return nil
	}
	var out []string
	for i := 0; i+1 < len(r); i++ {
		if r[i] == r[i+1] {
			continue
		}
		r[i], r[i+1] = r[i+1], r[i]
		out = append(out, string(r))
		r[i], r[i+1] = r[i+1], r[i]
	}
	return out
}
