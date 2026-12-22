// Package chunk cuts a text into pieces small enough for an embedding model to
// read whole. It never rewrites the text: the pieces are consecutive slices of
// the source and concatenating them gives it back.
package chunk

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Counter reports the number of model tokens in text, without [CLS]/[SEP].
type Counter func(text string) int

// Lang selects which boundaries count as structure.
type Lang int

const (
	Prose Lang = iota
	Markdown
	Code
	Data
)

// LangOf picks the Lang from a file's extension. Unknown extensions are Prose.
func LangOf(p string) Lang {
	switch strings.ToLower(path.Ext(strings.ReplaceAll(p, `\`, "/"))) {
	case ".md", ".markdown", ".mdx":
		return Markdown
	case ".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".rs", ".java", ".c", ".h", ".cc", ".cpp", ".hpp",
		".cs", ".rb", ".php", ".swift", ".kt", ".scala", ".sh", ".sql", ".proto":
		return Code
	case ".json", ".yaml", ".yml", ".toml", ".csv", ".xml":
		return Data
	}
	return Prose
}

// Options controls Split.
type Options struct {
	MaxTokens int     // content budget per chunk (> 0)
	Window    int     // hard cap on Count(Embed): model window minus specials and DocPrefix
	Count     Counter // nil = Estimate
	Lang      Lang
	Path      string // shown in Embed as ShortPath(Path); "" = none
	NoContext bool   // Embed == Text
}

// Chunk is one piece of a source text.
type Chunk struct {
	Text  string // src[Start:End]
	Embed string // Text preceded by the path and heading, for the embedder only

	Start, End    int    // byte offsets in the source
	Line, LineEnd int    // 1-based lines of the first and last non-space byte
	Heading       string // markdown heading path "A > B", or the enclosing declaration line
}

// Split cuts src into chunks of at most o.MaxTokens tokens each, preferring
// headings and declarations, then blank lines, then line ends, then spaces.
func Split(src string, o Options) []Chunk {
	if src == "" {
		return nil
	}
	count := o.Count
	if count == nil {
		count = Estimate
	}
	max := o.MaxTokens
	if o.Window > 0 && (max <= 0 || max > o.Window) {
		max = o.Window
	}
	if max < 1 {
		max = 1
	}

	s := scan(src, o.Lang)
	sp := splitter{src: src, max: max, count: count, scan: s}
	sp.split(0, len(src), levelStructure, count(src), false)
	ends := sp.merge()

	out := make([]Chunk, 0, len(ends))
	start := 0
	for _, end := range ends {
		c := Chunk{Text: src[start:end], Start: start, End: end, Line: 1, LineEnd: 1}
		trimmed := strings.TrimRightFunc(c.Text, unicode.IsSpace)
		if lead := len(c.Text) - len(strings.TrimLeftFunc(c.Text, unicode.IsSpace)); lead < len(c.Text) {
			c.Line = s.line(start + lead)
			c.LineEnd = s.line(start + len(trimmed) - 1)
			c.Heading = s.heading(start + lead)
		}
		c.Embed = embedText(c, o, count)
		out = append(out, c)
		start = end
	}
	return out
}

type piece struct {
	end, tokens int
	midWord     bool // starts inside a word, so token counts do not simply add
}

type splitter struct {
	src    string
	max    int
	count  Counter
	scan   *scanned
	pieces []piece
}

// split appends the pieces of src[start:end], which holds n tokens, cutting at
// the strongest kind of boundary it contains until every piece fits.
func (sp *splitter) split(start, end, level, n int, midWord bool) {
	if n <= sp.max {
		sp.pieces = append(sp.pieces, piece{end, n, midWord})
		return
	}
	if level < levelSpace {
		sp.halve(start, end, n, midWord)
		return
	}
	cuts := sp.scan.cuts(sp.src, start, end, level)
	if len(cuts) == 0 {
		sp.split(start, end, level-1, n, midWord)
		return
	}
	from := start
	for _, to := range append(cuts, end) {
		sp.split(from, to, level-1, sp.count(sp.src[from:to]), midWord && from == start)
		from = to
	}
}

// halve cuts a run with no usable boundary at the rune nearest the middle of
// its text, leaving the blank space at either end out of the reckoning.
func (sp *splitter) halve(start, end, n int, midWord bool) {
	run := sp.src[start:end]
	from := end - len(strings.TrimLeftFunc(run, unicode.IsSpace))
	to := start + len(strings.TrimRightFunc(run, unicode.IsSpace))
	mid := from + (to-from)/2
	for mid > from && !utf8.RuneStart(sp.src[mid]) {
		mid--
	}
	if mid == from { // one rune, or a run of continuation bytes
		for mid = from + 1; mid < to && !utf8.RuneStart(sp.src[mid]); mid++ {
		}
	}
	// A cut must not leave a whitespace-only side.
	if mid >= to || isBlank(sp.src[start:mid]) || isBlank(sp.src[mid:end]) {
		sp.pieces = append(sp.pieces, piece{end, n, midWord})
		return
	}
	sp.split(start, mid, levelRune, sp.count(sp.src[start:mid]), midWord)
	sp.split(mid, end, levelRune, sp.count(sp.src[mid:end]), true)
}

// merge joins neighbouring pieces while they fit and returns where each chunk ends.
func (sp *splitter) merge() []int {
	var ends []int
	start, prevEnd, total := 0, 0, 0
	for _, p := range sp.pieces {
		if prevEnd > start {
			sum := total + p.tokens
			if p.midWord {
				sum = sp.count(sp.src[start:p.end])
			}
			if sum <= sp.max {
				prevEnd, total = p.end, sum
				continue
			}
			ends = append(ends, prevEnd)
			start = prevEnd
		}
		prevEnd, total = p.end, p.tokens
	}
	return append(ends, prevEnd)
}

func isBlank(s string) bool { return strings.TrimSpace(s) == "" }

// ShortPath keeps the last four components of p, separated by '/'.
func ShortPath(p string) string {
	if p == "" {
		return ""
	}
	parts := strings.Split(strings.ReplaceAll(p, `\`, "/"), "/")
	if len(parts) > 4 {
		parts = parts[len(parts)-4:]
	}
	return strings.Join(parts, "/")
}

// embedText puts the path and heading before the chunk text, giving up heading
// detail first and then the path if the result would not fit the window.
func embedText(c Chunk, o Options, count Counter) string {
	if o.NoContext || isBlank(c.Text) {
		return c.Text
	}
	where, heading := ShortPath(o.Path), c.Heading
	if heading != "" {
		if o.Lang == Markdown {
			parent, last := "", heading
			if i := strings.LastIndex(heading, " > "); i >= 0 {
				parent, last = heading[:i], heading[i+len(" > "):]
			}
			first, _, _ := strings.Cut(strings.TrimSpace(c.Text), "\n")
			if strings.TrimSpace(strings.TrimLeft(first, "#")) == last {
				heading = parent
			}
		} else if strings.Contains(c.Text, heading) {
			heading = ""
		}
	}
	build := func(heading, where string) string {
		out := c.Text
		if heading != "" {
			out = heading + "\n" + out
		}
		if where != "" {
			out = where + "\n" + out
		}
		return out
	}
	fits := func(s string) bool { return o.Window <= 0 || count(s) <= o.Window }

	if s := build(heading, where); fits(s) {
		return s
	}
	for heading != "" {
		if i := strings.Index(heading, " > "); i >= 0 {
			heading = heading[i+len(" > "):]
		} else if i := strings.LastIndexFunc(heading, unicode.IsSpace); i >= 0 {
			heading = strings.TrimSpace(heading[:i])
		} else {
			heading = ""
		}
		if s := build(heading, where); fits(s) {
			return s
		}
	}
	return c.Text
}
