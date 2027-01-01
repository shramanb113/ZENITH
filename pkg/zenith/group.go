package zenith

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/index"
)

// Grouped fusion: a document's keyword and vector evidence is combined before
// ranking (see internal/core/index/group.go). Experimental, off by default: it
// stays only if its measurement wins.

// KeywordAggregate is how FuseByDocument makes a document's keyword score. Its
// vector score is always its best passage's.
type KeywordAggregate int

const (
	KeywordBest KeywordAggregate = iota // the best passage's
	KeywordSum                          // the passages' BM25 added up
)

// FuseByDocument ranks a document stored in parts as one candidate instead of
// part by part. Search returns it once, with its best part (Result.Chunks holds
// that part only). Retrieve takes documents in fused order, each with up to
// RetrieveOptions.MaxPerSource passages, best first.
//
// Experimental.
func FuseByDocument(k KeywordAggregate) SearchOption {
	return func(o *searchOptions) {
		if k != KeywordBest && k != KeywordSum {
			o.setErr(fmt.Errorf("%w: FuseByDocument(%d)", ErrInvalidOption, k))
			return
		}
		o.byDocument, o.weights.GroupAgg = true, index.AggMax
		if k == KeywordSum {
			o.weights.GroupAgg = index.AggSumBM25
		}
	}
}

// GroupFiles is FuseByDocument that also ranks the passages of one file as one
// candidate, so Search returns a file once, as its best passage. Its keyword
// score is KeywordBest unless FuseByDocument says otherwise.
//
// Experimental.
func GroupFiles() SearchOption {
	return func(o *searchOptions) { o.byDocument, o.groupFiles = true, true }
}

// WithMinMaxFusion fuses the keyword and vector lists by their min-max
// normalised scores, alpha*vector + (1-alpha)*keyword, instead of by rank. The
// vector and RRF weights then have no effect, and a document holding one of the
// query's identifiers (WithIdentBoost, any weight) gets 1 added to its keyword
// score. An alpha outside 0 to 1 makes Search return an error wrapping
// ErrInvalidOption.
//
// Experimental.
func WithMinMaxFusion(alpha float64) SearchOption {
	return func(o *searchOptions) {
		if !(alpha >= 0 && alpha <= 1) {
			o.setErr(fmt.Errorf("%w: WithMinMaxFusion(%v)", ErrInvalidOption, alpha))
			return
		}
		o.weights.Fusion = "minmax:" + strconv.FormatFloat(alpha, 'g', -1, 64)
	}
}

// rankingWeights are the weights one query is ranked with.
func (o *searchOptions) rankingWeights(query string) index.Weights {
	w := weightsFor(query, o.weights)
	if o.byDocument {
		w.Group, w.GroupTag = documentGroup(o.groupFiles), "parts"
		if o.groupFiles {
			w.GroupTag = "parts+files"
		}
	}
	return w
}

// filePath is the path of the file a passage was cut from.
func filePath(id string, attrs index.Attrs) (string, bool) {
	ref, ok := fileChunk(id, attrs)
	return ref.Doc, ok
}

// documentGroup groups passages as Search's results do (parseChunkID) and, when
// files is set, a file's passages too. A file's key starts with "||", which no
// document's can, so a file and a document of the same name stay two groups.
func documentGroup(files bool) index.GroupFunc {
	return func(id string, attrs index.Attrs) (string, bool) {
		// Only a "||" id can be a part, and every candidate passes through here.
		if strings.Contains(id, "||") {
			if doc, c := parseChunkID(id); c != nil {
				return doc, true
			}
		}
		if files {
			if ref, ok := fileChunk(id, attrs); ok {
				return "||" + ref.Doc, true
			}
		}
		return "", false
	}
}

// expandGroups lists each group's passages after its best one, up to perGroup
// of them in all (0 or less is unlimited) and limit passages over every group.
func expandGroups(raw []index.SearchResponse, perGroup, limit int) []index.SearchResponse {
	out := make([]index.SearchResponse, 0, min(limit, len(raw)))
	for _, r := range raw {
		if len(out) >= limit {
			break
		}
		out = append(out, r)
		for i, id := range r.Rest {
			if len(out) >= limit || perGroup > 0 && i+2 > perGroup {
				break
			}
			out = append(out, index.SearchResponse{ID: id, Score: r.Score})
		}
	}
	return out
}
