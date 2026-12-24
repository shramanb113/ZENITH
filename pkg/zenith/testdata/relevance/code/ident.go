package analysis

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// minIdentRunes is the shortest token taken for an identifier.
const minIdentRunes = 4

// Identifiers returns the code identifiers a query names outside double
// quotes, as typed, each once, in order. An identifier is a run of letters,
// digits, '_' and '.' of at least four runes that holds a letter and either has
// '_' or '.' inside, is camelCase or PascalCase with an inner capital, or mixes
// letters and digits. The letter is required so that a decimal or a year is not
// one. Quotes pair left to right; an unpaired one is ordinary text.
func Identifiers(query string) []string {
	var out []string
	notInToken := func(r rune) bool {
		return r != '_' && r != '.' && !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	}
	for _, tok := range strings.FieldsFunc(unquoted(query), notInToken) {
		tok = strings.Trim(tok, ".") // sentence punctuation
		if isIdentifier(tok) && !slices.Contains(out, tok) {
			out = append(out, tok)
		}
	}
	return out
}

// unquoted is query without its double-quoted parts.
func unquoted(query string) string {
	var b strings.Builder
	for {
		before, after, ok := strings.Cut(query, `"`)
		if !ok {
			break
		}
		_, rest, ok := strings.Cut(after, `"`)
		if !ok {
			break
		}
		b.WriteString(before)
		b.WriteByte(' ')
		query = rest
	}
	b.WriteString(query)
	return b.String()
}

func isIdentifier(tok string) bool {
	if utf8.RuneCountInString(tok) < minIdentRunes {
		return false
	}
	var letter, digit, lower, innerUpper bool
	for i, r := range tok {
		switch {
		case unicode.IsLetter(r):
			letter = true
			lower = lower || unicode.IsLower(r)
			innerUpper = innerUpper || (i > 0 && unicode.IsUpper(r))
		case unicode.IsDigit(r):
			digit = true
		}
	}
	// "Inside": '_' or '.' left after those at either end are set aside.
	joined := strings.ContainsAny(strings.Trim(tok, "_."), "_.")
	return letter && (joined || (lower && innerUpper) || digit)
}
