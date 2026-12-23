package index

import (
	"encoding/json"

	"github.com/shramanb113/ZENITH/internal/core/retrieval"
	"github.com/shramanb113/ZENITH/internal/core/segment"
)

// A document may carry, beside its own vector, one for each of its sentence
// groups (retrieval.SentenceGroups). They are kept as they are stored: float16,
// L2-normalised, one after another, each as long as the document's vector. They
// live and die with that vector.

// groupVersion is the grouping rule recorded with stored group vectors. A
// variable so that tests can write another.
var groupVersion = retrieval.GroupVersion

// EncodeGroups converts group vectors to the form BatchDoc.Groups takes. It
// returns nil unless every vector is usable and they are all of one size: a
// partial set would rank a document by the pieces that happened to embed.
func EncodeGroups(vecs [][]float32) []uint16 {
	if len(vecs) == 0 {
		return nil
	}
	dims := len(vecs[0])
	out := make([]uint16, 0, len(vecs)*dims)
	for _, v := range vecs {
		n := normalizeVector(v)
		if n == nil || len(n) != dims {
			return nil
		}
		out = append(out, FloatsToFloat16(n)...)
	}
	return out
}

// usableGroups returns groups if they can stand beside a vector of dims values.
func usableGroups(groups []uint16, dims int) []uint16 {
	if dims == 0 || len(groups) == 0 || len(groups)%dims != 0 {
		return nil
	}
	return groups
}

// segmentMeta is what a segment records about itself beyond its contents.
type segmentMeta struct {
	SentenceGroups int `json:"sentence_groups"`
}

// groupsReadable reports whether s's group vectors follow this build's rule.
func groupsReadable(s *segment.Segment) bool {
	var m segmentMeta
	return json.Unmarshal(s.Meta(), &m) == nil && m.SentenceGroups == groupVersion
}

// groups returns the group vectors of a row, if this build can use them.
func (l *segLayer) groups(row int) []uint16 {
	if !l.groupsOK {
		return nil
	}
	return l.seg.Groups(row)
}

// groupsOf returns the group vectors of a live document (nil if none). Aliases
// a segment's mapping or the delta. Engine.mu held.
func (e *Engine) groupsOf(id uint64) []uint16 {
	if ent, ok := e.vectors.GetVectors()[id]; ok {
		return ent.Groups
	}
	if e.frozen != nil && e.frozen.live(id) {
		return e.frozen.vectors.GetVectors()[id].Groups
	}
	if li, row, ok := e.locate(id); ok {
		return e.segs[li].groups(row)
	}
	return nil
}

// GroupsOf returns a copy of the group vectors stored with the document
// originalID, or nil if it has none.
func (e *Engine) GroupsOf(originalID string) []uint16 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return append([]uint16(nil), e.groupsOf(internalDocID(originalID))...)
}
