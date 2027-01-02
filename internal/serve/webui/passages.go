package webui

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/webui/app"
)

// marker splits a passage into runs, marking the words of query. Words are
// compared as the index compares them (stemmed, without stop words). A query
// word the passage does not have also marks words one typing mistake from it.
func (s *Server) marker(query string) func(text string) []app.Segment {
	terms := s.ana.TokenizeExact(query)
	return func(text string) []app.Segment {
		spans := s.ana.AnalyzeSpans(text)
		present := map[string]bool{}
		for _, sp := range spans {
			present[sp.Term] = true
		}
		hit := func(word string) bool {
			for _, term := range terms {
				if word == term || !present[term] && oneMistake(term, word) {
					return true
				}
			}
			return false
		}
		runes := []rune(text)
		out := []app.Segment{}
		done := 0
		for _, sp := range spans {
			if !hit(sp.Term) || sp.Start < done || sp.End > len(runes) {
				continue
			}
			if sp.Start > done {
				out = append(out, app.Segment{Text: string(runes[done:sp.Start])})
			}
			out = append(out, app.Segment{Text: string(runes[sp.Start:sp.End]), Hit: true})
			done = sp.End
		}
		if done < len(runes) {
			out = append(out, app.Segment{Text: string(runes[done:])})
		}
		return out
	}
}

// oneMistake reports whether b is a typed wrongly once: a letter missing,
// added, changed or swapped with its neighbour. Words under four letters are
// left alone, as too many differ by one.
func oneMistake(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) < 4 && len(y) <= 4 || len(y)-len(x) > 1 {
		return false
	}
	i := 0
	for i < len(x) && x[i] == y[i] {
		i++
	}
	if len(x) < len(y) {
		return slices.Equal(x[i:], y[i+1:])
	}
	if i == len(x) {
		return true
	}
	swapped := i+1 < len(x) && x[i] == y[i+1] && x[i+1] == y[i] && slices.Equal(x[i+2:], y[i+2:])
	return swapped || slices.Equal(x[i+1:], y[i+1:])
}

// shortName is a file's path from the folder that was indexed, that folder's
// name included; any other source is shown as it is.
func shortName(source string, attrs map[string]any) string {
	if root, _ := attrs["_root"].(string); root != "" {
		if rel, err := filepath.Rel(filepath.Dir(root), source); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel)
		}
	}
	if filepath.IsAbs(source) {
		return filepath.Base(source)
	}
	return source
}

// location is where in its file a passage is. A PDF's lines are lines of the
// text taken from a page, so only the page is given.
func location(attrs map[string]any) string {
	if page, ok := number(attrs["_page"]); ok {
		return "page " + strconv.Itoa(page)
	}
	first, ok := number(attrs["_line"])
	if !ok {
		return ""
	}
	if last, ok := number(attrs["_line_end"]); ok && last > first {
		return "lines " + strconv.Itoa(first) + "–" + strconv.Itoa(last)
	}
	return "line " + strconv.Itoa(first)
}

func number(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, n > 0
	case int64:
		return int(n), n > 0
	case float64:
		return int(n), n > 0
	}
	return 0, false
}

var codeFiles = strings.Fields(".bash .c .cc .cpp .cs .css .dart .go .h .hpp .html .java .js .json .jsx .kt .lua .php " +
	".proto .ps1 .py .rb .rs .scala .sh .sql .swift .toml .ts .tsx .xml .yaml .yml .zig")

// isCode reports whether a passage of source is set in monospace.
func isCode(source string) bool {
	return slices.Contains(codeFiles, strings.ToLower(filepath.Ext(source)))
}

// collectionName makes a collection name of a folder's name.
func collectionName(dir string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(filepath.Base(dir)) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	name := strings.TrimLeft(b.String(), "_-")
	if len(name) > 63 {
		name = name[:63]
	}
	if !collections.ValidID(name) {
		return "folder"
	}
	return name
}

// duration is a search time for reading.
func duration(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return "<1 ms"
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + " s"
}

// thousands writes n, which is not negative, with separators.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func plural(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return thousands(n) + " " + what
}
