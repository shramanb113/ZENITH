package index

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/ann"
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

// LacksGroups reports whether the document originalID has a vector and text of
// two or more sentence groups, but no group vectors this build can use.
func (e *Engine) LacksGroups(originalID string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	id := internalDocID(originalID)
	if e.vecOf(id) == nil || len(e.groupsOf(id)) > 0 {
		return false
	}
	text, ok := e.textOf(id)
	return ok && retrieval.SentenceGroups(text) != nil
}

// StoredCosines returns the cosine of query with the vector stored for the
// document originalID and with each of its sentence-group vectors; ok is false
// when the document has no vector or query does not fit it.
func (e *Engine) StoredCosines(query []float32, originalID string) (passage float64, groups []float64, ok bool) {
	q := normalizeVector(query)
	e.mu.RLock()
	defer e.mu.RUnlock()
	id := internalDocID(originalID)
	vec := e.vecOf(id)
	if len(q) == 0 || len(vec) != len(q) {
		return 0, nil, false
	}
	stored := usableGroups(e.groupsOf(id), len(q))
	for from := 0; from < len(stored); from += len(q) {
		groups = append(groups, ann.DotF32F16(q, stored[from:from+len(q)]))
	}
	return ann.DotF32F16(q, vec), groups, true
}

// maxGroupFailures is how many batches in a row may fail before AttachGroups
// gives up, so that a model that has gone away is not asked for every batch.
const maxGroupFailures = 3

// AttachGroups embeds the sentence groups of every document that has a vector
// and sets its Groups. A document whose groups cannot all be embedded gets
// none and is searched by its own vector alone: those documents are returned,
// with the last error, for the caller to report. Nothing is indexed, and Engine.mu is not taken.
//
// The texts are embedded in batches ordered by length and content, so that a
// model whose output depends on its batch builds the same index every time.
// The vectors stay out of the embedding caches (see EmbedScratch).
func (e *Engine) AttachGroups(ctx context.Context, docs []*BatchDoc) (missing []*BatchDoc, err error) {
	type piece struct {
		text       string
		doc, group int
	}
	var pieces []piece
	vecs := make([][][]float32, len(docs))
	for i, d := range docs {
		if normalizeVector(d.Vector) == nil {
			continue
		}
		groups := retrieval.SentenceGroups(d.Text)
		vecs[i] = make([][]float32, len(groups))
		for j, g := range groups {
			pieces = append(pieces, piece{g, i, j})
		}
	}
	slices.SortStableFunc(pieces, func(a, b piece) int {
		return cmp.Or(cmp.Compare(len(a.text), len(b.text)), strings.Compare(a.text, b.text))
	})
	failures := 0
	for from := 0; from < len(pieces) && failures < maxGroupFailures && ctx.Err() == nil; from += docEmbedBatch {
		batch := pieces[from:min(from+docEmbedBatch, len(pieces))]
		texts := make([]string, len(batch))
		for i, p := range batch {
			texts[i] = p.text
		}
		out, eerr := e.EmbedScratch(ctx, texts)
		if eerr != nil {
			failures++
			err = eerr
			continue
		}
		failures = 0
		for i, p := range batch {
			vecs[p.doc][p.group] = out[i]
		}
	}
	for i, d := range docs {
		// A group left without a vector makes EncodeGroups return nil.
		if g := EncodeGroups(vecs[i]); len(g) == len(vecs[i])*len(d.Vector) {
			d.Groups = g
		}
		if len(vecs[i]) > 0 && len(d.Groups) == 0 {
			missing = append(missing, d)
		}
	}
	return missing, err
}

// groupCandidates is how many of the vector pass's best documents the second
// pass reads group vectors for. A document ranked below it by its own vector is
// not reached.
const groupCandidates = 300

// rescoreByGroups raises the score of each of the leading groupCandidates to
// that of its best sentence group, when that is higher. Engine.mu and the
// vector lock held for reading.
func (e *Engine) rescoreByGroups(query []float32, scores map[uint64]float64) {
	if len(query) == 0 {
		return
	}
	ids := slices.Collect(maps.Keys(scores))
	// Ties by id, so that which documents make the cut does not vary.
	slices.SortFunc(ids, func(a, b uint64) int {
		return cmp.Or(cmp.Compare(scores[b], scores[a]), cmp.Compare(a, b))
	})
	for _, id := range ids[:min(groupCandidates, len(ids))] {
		groups := usableGroups(e.groupsOf(id), len(query))
		for from := 0; from < len(groups); from += len(query) {
			if s := ann.DotF32F16(query, groups[from:from+len(query)]); s > scores[id] {
				scores[id] = s
			}
		}
	}
}
