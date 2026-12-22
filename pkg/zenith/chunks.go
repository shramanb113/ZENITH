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
	if strings.Contains(id, "||") {
		return chunkid.Ref{}, false // parseChunkID's own form
	}
	ref, ok := chunkid.Parse(id)
	if !ok {
		return chunkid.Ref{}, false
	}
	for _, name := range []string{"source", "_page", "_chunk"} {
		if _, has := attrs[name]; has {
			return ref, true
		}
	}
	return chunkid.Ref{}, false
}
