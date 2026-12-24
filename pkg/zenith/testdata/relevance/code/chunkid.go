// Package chunkid is the one definition of how a passage's id names the file it
// was cut from.
package chunkid

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// PositionAttrs are the attributes that place a passage in its document. Only
// ZENITH sets them.
var PositionAttrs = []string{"_start", "_end", "_line", "_line_end", "_heading", "_part"}

// Ref is where a chunk came from.
type Ref struct {
	Doc   string // the file or document the chunk came from
	Page  int    // 0 = none
	Index int
	Kind  string // "", "img", "ocr" or "part"
}

// String is the id the chunk is stored under.
func (r Ref) String() string {
	switch {
	case r.Kind == "part":
		return Part(r.Doc, r.Index)
	case r.Kind == "img":
		return fmt.Sprintf("%s#p%d#img%d", r.Doc, r.Page, r.Index)
	case r.Kind == "ocr" && r.Page > 0:
		return fmt.Sprintf("%s#ocr%d#c%d", r.Doc, r.Page, r.Index)
	case r.Kind == "ocr":
		return fmt.Sprintf("%s#ocr#c%d", r.Doc, r.Index)
	case r.Page > 0:
		return fmt.Sprintf("%s#p%d#c%d", r.Doc, r.Page, r.Index)
	default:
		return fmt.Sprintf("%s#c%d", r.Doc, r.Index)
	}
}

// Part is the id of piece i of a document that was too long to embed whole.
// Callers cannot use "||" in an id, so it cannot collide with one of theirs.
func Part(doc string, i int) string {
	return fmt.Sprintf("%s||c%d", doc, i)
}

// Every pattern is anchored at the end and tried longest first, so that a file
// name containing '#' keeps it.
var (
	paged  = regexp.MustCompile(`^(.+)#p(\d+)#(c|img)(\d+)$`)
	ocr    = regexp.MustCompile(`^(.+)#ocr(\d*)#c(\d+)$`)
	plain  = regexp.MustCompile(`^(.+)#c(\d+)$`)
	part   = regexp.MustCompile(`^(.+)\|\|c(\d+)$`)
	pageOf = regexp.MustCompile(`#(p\d+|ocr\d*)$`)
	legacy = regexp.MustCompile(`^(.+?)\|\|p(\d+)\|\|c(\d+)(?:\|\|.*)?$`)
)

// Parse reads a chunk id in any form ZENITH has stored; false means id is not
// one. A caller's own id can have the same shape, so a '#' id is only a chunk
// when the document's attributes say ZENITH cut it from a file.
func Parse(id string) (Ref, bool) {
	if strings.Contains(id, "||") {
		// The last "||": a document's own id may end in "|".
		if m := part.FindStringSubmatch(id); m != nil && !strings.Contains(m[1], "||") {
			return Ref{Doc: m[1], Index: number(m[2]), Kind: "part"}, true
		}
		m := legacy.FindStringSubmatch(id)
		if m == nil {
			return Ref{}, false
		}
		return Ref{Doc: m[1], Page: number(m[2]), Index: number(m[3])}, true
	}
	if m := paged.FindStringSubmatch(id); m != nil {
		r := Ref{Doc: m[1], Page: number(m[2]), Index: number(m[4])}
		if m[3] == "img" {
			r.Kind = "img"
		}
		return r, true
	}
	if m := ocr.FindStringSubmatch(id); m != nil {
		return Ref{Doc: m[1], Page: number(m[2]), Index: number(m[3]), Kind: "ocr"}, true
	}
	if m := plain.FindStringSubmatch(id); m != nil {
		return Ref{Doc: m[1], Index: number(m[2])}, true
	}
	return Ref{}, false
}

// ReadsAsPage reports whether a file with this id would have passage ids that
// read as those of one page of another file: "a#p2" + "#c0" is page 2 of "a".
func ReadsAsPage(file string) bool {
	return pageOf.MatchString(file)
}

// number reads digits the patterns have already checked; "" is 0.
func number(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
