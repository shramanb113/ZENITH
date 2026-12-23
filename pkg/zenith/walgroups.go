package zenith

import (
	"encoding/binary"

	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// Sentence-group vectors follow a WAL put value that is otherwise unchanged:
//
//	'G' | grouping version | u32 count | count*2 bytes (float16, big-endian)
//
// A trailer rather than a new value tag: a release without sentence groups
// reads an unknown tag as the document's text, while a trailer it merely
// cannot parse costs the record's attributes, not its text or vector. Such a
// release never sees one after a clean close, which empties the log.
const walGroupsMark = 'G'

// withWALGroups appends groups to a value made by encodeWALValue.
func withWALGroups(value []byte, groups []uint16) []byte {
	if len(groups) == 0 {
		return value
	}
	value = append(value, walGroupsMark, byte(retrieval.GroupVersion))
	value = binary.BigEndian.AppendUint32(value, uint32(len(groups)))
	for _, g := range groups {
		value = binary.BigEndian.AppendUint16(value, g)
	}
	return value
}

// splitWALGroups returns a put value without its trailer, and the trailer's
// group vectors: nil when there are none or they follow another grouping rule.
func splitWALGroups(value []byte) (body []byte, groups []uint16) {
	if len(value) == 0 || value[0] != walValueHasAttrs {
		return value, nil
	}
	// Past the tag come the text, the vector and the attributes, each counted.
	end := uint64(1)
	for _, width := range []uint64{1, 4, 1} {
		if end+4 > uint64(len(value)) {
			return value, nil
		}
		end += 4 + width*uint64(binary.BigEndian.Uint32(value[end:]))
	}
	if end+6 > uint64(len(value)) || value[end] != walGroupsMark {
		return value, nil
	}
	body, trailer := value[:end], value[end:]
	n := uint64(binary.BigEndian.Uint32(trailer[2:6]))
	if 6+2*n != uint64(len(trailer)) {
		return value, nil
	}
	if int(trailer[1]) == retrieval.GroupVersion && n > 0 {
		groups = make([]uint16, n)
		for i := range groups {
			groups[i] = binary.BigEndian.Uint16(trailer[6+2*i:])
		}
	}
	return body, groups
}
