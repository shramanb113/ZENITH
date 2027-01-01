package index

import (
	"encoding/binary"
	"math"
)

// Encoders for the retired journal format, kept so the decoder stays tested.

// withJournalGroups puts groups in front of a journalled value.
func withJournalGroups(value []byte, groups []uint16) []byte {
	if len(groups) == 0 {
		return value
	}
	out := append(make([]byte, 0, len(journalMagicV3)+1+binary.MaxVarintLen64+2*len(groups)+len(value)), journalMagicV3...)
	out = append(out, byte(groupVersion))
	out = binary.AppendUvarint(out, uint64(len(groups)))
	for _, g := range groups {
		out = binary.LittleEndian.AppendUint16(out, g)
	}
	return append(out, value...)
}

func encodeJournalValue(text string, vector []float32, attrs Attrs) []byte {
	enc := encodeAttrs(attrs)
	if len(enc) == 0 && len(vector) == 0 {
		return []byte(text)
	}

	var attrsLenBuf [binary.MaxVarintLen64]byte
	attrsLenN := binary.PutUvarint(attrsLenBuf[:], uint64(len(enc)))

	var vecDimBuf [binary.MaxVarintLen64]byte
	vecDimN := binary.PutUvarint(vecDimBuf[:], uint64(len(vector)))

	out := make([]byte, 0, len(journalMagicV2)+attrsLenN+len(enc)+vecDimN+len(vector)*4+len(text))
	out = append(out, journalMagicV2...)
	out = append(out, attrsLenBuf[:attrsLenN]...)
	out = append(out, enc...)
	out = append(out, vecDimBuf[:vecDimN]...)
	for _, f := range vector {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(f))
		out = append(out, b[:]...)
	}
	return append(out, text...)
}
