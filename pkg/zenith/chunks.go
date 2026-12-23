package zenith

import (
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/core/index"
)

// fileChunk reports the file a passage was cut from. The id's shape is not
// enough, since callers name documents as they like: the passage must also
// carry an attribute that AddFile or file ingestion sets.
func fileChunk(id string, attrs index.Attrs) (chunkid.Ref, bool) {
	// The cheap checks come first: most ids are not file passages, and parsing
	// one runs several patterns.
	if !strings.Contains(id, "#") || strings.Contains(id, "||") { // "||" is parseChunkID's own form
		return chunkid.Ref{}, false
	}
	for _, name := range []string{"source", "_page", "_chunk"} {
		if _, has := attrs[name]; has {
			return chunkid.Parse(id)
		}
	}
	return chunkid.Ref{}, false
}
