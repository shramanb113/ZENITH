package chunk

import (
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Boundary strengths, strongest last. A rune boundary is below levelSpace.
const (
	levelRune = iota
	levelSpace
	levelLine
	levelBlank
	levelStructure
)

// declKeywords open a declaration when they start a code line in column 0.
// One list serves every language: a wrong match only costs a less tidy cut.
var declKeywords = []string{
	"func", "type", "var", "const", "import", // Go
	"def", "class", "async def", // Python
	"export", "function", "interface", // JavaScript, TypeScript
	"fn", "impl", "struct", "enum", "trait", "mod", "pub", // Rust
}

type headingAt struct {
	pos  int
	path string
}

// scanned holds the line structure of a source text.
type scanned struct {
	lineStarts []int       // byte offset of every line
	structure  []int       // line starts that open a section or a declaration
	blank      []int       // non-blank line starts that follow a blank line
	nonBlank   []int       // non-blank line starts
	headings   []headingAt // heading in force from pos on
}

func scan(src string, lang Lang) *scanned {
	s := &scanned{}
	var (
		fence    string
		stack    []string // markdown headings, by level
		lead     = -1     // first line of the comment block directly above
		wasBlank bool
	)
	for start := 0; start < len(src); {
		end := len(src)
		if i := strings.IndexByte(src[start:], '\n'); i >= 0 {
			end = start + i + 1
		}
		line := strings.TrimRight(src[start:end], " \t\r\n")
		s.lineStarts = append(s.lineStarts, start)
		if line == "" {
			wasBlank, lead = true, -1
			start = end
			continue
		}
		s.nonBlank = append(s.nonBlank, start)
		if wasBlank {
			s.blank = append(s.blank, start)
		}
		wasBlank = false

		switch lang {
		case Markdown:
			t := strings.TrimLeft(line, " ")
			switch {
			case fence != "":
				if strings.HasPrefix(t, fence) {
					fence = ""
				}
			case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
				fence = t[:3]
			case len(line)-len(t) <= 3:
				level := len(t) - len(strings.TrimLeft(t, "#"))
				if level < 1 || level > 6 || (len(t) > level && t[level] != ' ') {
					break
				}
				title := strings.TrimSpace(t[level:])
				for len(stack) < level {
					stack = append(stack, "")
				}
				stack = append(stack[:level-1], title)
				parts := slices.DeleteFunc(slices.Clone(stack), func(p string) bool { return p == "" })
				s.structure = append(s.structure, start)
				s.headings = append(s.headings, headingAt{start, strings.Join(parts, " > ")})
			}
		case Code:
			switch {
			case isDecl(line):
				at := start
				if lead >= 0 {
					at = lead
				}
				if n := len(s.structure); n == 0 || s.structure[n-1] < at {
					s.structure = append(s.structure, at)
				}
				s.headings = append(s.headings, headingAt{at, line})
				if !strings.HasPrefix(line, "@") {
					lead = -1
				} else if lead < 0 {
					lead = start
				}
			case isLead(line):
				if lead < 0 {
					lead = start
				}
			default:
				lead = -1
			}
		}
		start = end
	}
	return s
}

func isDecl(line string) bool {
	if strings.HasPrefix(line, "@") {
		return true
	}
	for _, k := range declKeywords {
		if rest, ok := strings.CutPrefix(line, k); ok && rest != "" && strings.ContainsRune(" (<", rune(rest[0])) {
			return true
		}
	}
	return false
}

// isLead reports a comment or attribute line that belongs to what follows it.
func isLead(line string) bool {
	for _, p := range []string{"//", "#", "/*", " *", "*/"} {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

// cuts returns, in order, the positions strictly inside (start, end) where the
// text may be cut at the given strength without leaving a whitespace-only side.
func (s *scanned) cuts(src string, start, end, level int) []int {
	var all []int
	switch level {
	case levelStructure:
		all = s.structure
	case levelBlank:
		all = s.blank
	case levelLine:
		all = s.nonBlank
	case levelSpace:
		space := false
		for i := start; i < end; {
			r, size := utf8.DecodeRuneInString(src[i:])
			if unicode.IsSpace(r) {
				space = true
			} else {
				if space {
					all = append(all, i)
				}
				space = false
			}
			i += size
		}
	}
	var out []int
	from := start
	for _, p := range all[sort.SearchInts(all, start+1):] {
		if p >= end {
			break
		}
		if !isBlank(src[from:p]) {
			out = append(out, p)
			from = p
		}
	}
	if n := len(out); n > 0 && isBlank(src[out[n-1]:end]) {
		out = out[:n-1]
	}
	return out
}

// line returns the 1-based line holding byte offset pos.
func (s *scanned) line(pos int) int {
	return sort.SearchInts(s.lineStarts, pos+1)
}

// heading returns the heading in force at pos.
func (s *scanned) heading(from int) string {
	i := sort.Search(len(s.headings), func(i int) bool { return s.headings[i].pos > from })
	if i == 0 {
		return ""
	}
	return s.headings[i-1].path
}
