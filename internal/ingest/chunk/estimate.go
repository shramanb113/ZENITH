package chunk

import "unicode"

// Estimate approximates the WordPiece token count of text for builds that have
// no tokenizer. It counts each punctuation mark and symbol, each CJK character,
// and one token per run of letters or digits plus one per six further runes.
// Counts of pieces cut at whitespace add up exactly.
func Estimate(text string) int {
	n, run := 0, 0
	flush := func() {
		if run > 0 {
			n += 1 + (run-1)/6
			run = 0
		}
	}
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana):
			flush()
			n++
		case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			run++
		case unicode.IsSpace(r) || unicode.IsControl(r):
			flush()
		default:
			flush()
			n++
		}
	}
	flush()
	return n
}
