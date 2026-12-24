package zenith

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
)

// ReadOptions says which part of a stored file or document ReadRange returns.
type ReadOptions struct {
	// StartLine and EndLine are 1-based and inclusive. 0 means the first and
	// the last line.
	StartLine, EndLine int
	// Page reads one page of a PDF. Lines then count within that page.
	Page int
	// MaxTokens bounds the returned text, at about four characters a token; the
	// text is cut after a whole line. 0 means 2000.
	MaxTokens int
}

// Span is a stretch of a stored file or document.
type Span struct {
	Text               string
	StartLine, EndLine int
	Page               int
	// Truncated reports that MaxTokens ended the text before EndLine.
	Truncated bool
}

// ReadRange returns lines of what is stored under id: a document added with Add,
// or a file added with AddFile or AddDir, named by its file id. It reads the
// index, not the disk, so it matches what Search and Retrieve cited. found is
// false when nothing is stored under id.
func (db *DB) ReadRange(id string, o ReadOptions) (span Span, found bool, err error) {
	if db == nil {
		return Span{}, false, errors.New("zenith: ReadRange called on nil DB")
	}
	if o.StartLine < 0 || o.EndLine < 0 || o.Page < 0 || (o.EndLine > 0 && o.EndLine < o.StartLine) {
		return Span{}, false, fmt.Errorf("zenith: %w: lines %d-%d, page %d", ErrInvalidOption, o.StartLine, o.EndLine, o.Page)
	}
	if id == "" {
		return Span{}, false, ErrInvalidID
	}
	text, found, err := db.Get(id)
	if err != nil {
		return Span{}, false, err
	}
	// An image with no readable text is stored under the file id itself, as is
	// a whole document: both are read as they are.
	if !found {
		if text, found = db.fileText(id, o.Page); !found {
			return Span{}, false, nil
		}
	}

	lines := strings.Split(strings.TrimSuffix(plainNewlines(text), "\n"), "\n")
	first, last := max(o.StartLine, 1), len(lines)
	if o.EndLine > 0 {
		last = min(o.EndLine, last)
	}
	span = Span{Page: o.Page}
	if first > last {
		return span, true, nil
	}
	budget := o.MaxTokens
	if budget <= 0 {
		budget = 2000
	}
	var b strings.Builder
	end, runes := first-1, 0
	for i := first; i <= last; i++ {
		line := lines[i-1]
		runes += utf8.RuneCountInString(line)
		if i > first {
			runes++ // the line break
		}
		// One line longer than the whole budget is still returned, so that a
		// caller reading on always moves forward.
		if i > first && (runes+3)/4 > budget { // as retrieval.ApproxTokens counts
			span.Truncated = true
			break
		}
		if i > first {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		end = i
	}
	span.Text, span.StartLine, span.EndLine = b.String(), first, end
	return span, true, nil
}

// plainNewlines turns Windows line endings into "\n". Text handed to a prompt
// or a terminal is read by lines, and a kept "\r" prints as a second break.
func plainNewlines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// fileText rebuilds a file from the passages AddFile cut from it: all of it, or
// one page of a PDF.
func (db *DB) fileText(id string, page int) (string, bool) {
	type passage struct {
		text              string
		page, start, line int
	}
	var all []passage
	for _, p := range db.IDs(id + "#") {
		// "a.txt#b.md#c0" starts with "a.txt#" and belongs to another file.
		if ref, ok := chunkid.Parse(p); !ok || ref.Doc != id {
			continue
		}
		attrs, err := db.GetAttrs(p)
		if err != nil || attrs == nil {
			continue
		}
		if _, ok := attrs["source"]; !ok {
			continue
		}
		if page > 0 && attrInt(attrs, "_page") != page {
			continue
		}
		text, ok, err := db.Get(p)
		if err != nil || !ok {
			continue
		}
		all = append(all, passage{text, attrInt(attrs, "_page"), attrInt(attrs, "_start"), attrInt(attrs, "_line")})
	}
	if len(all) == 0 {
		return "", false
	}
	slices.SortFunc(all, func(a, b passage) int {
		if a.page != b.page {
			return a.page - b.page
		}
		return a.start - b.start
	})
	var b strings.Builder
	lines, lastPage := 1, all[0].page
	for _, p := range all {
		// Lines number from 1 on every page of a PDF.
		if p.page != lastPage {
			b.WriteByte('\n')
			lines, lastPage = 1, p.page
		}
		// Blank stretches are not stored; keep later line numbers right.
		for ; p.line > lines; lines++ {
			b.WriteByte('\n')
		}
		b.WriteString(p.text)
		lines += strings.Count(p.text, "\n")
	}
	return b.String(), true
}
