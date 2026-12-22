package wal

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
)

// AppendAtomic writes records as ONE log entry (one CRC, one fsync). After a
// crash recovery returns either the whole batch or none of it, unlike
// AppendBatch, whose per-record entries can survive as a prefix. Records may
// only be Put or Delete. The returned sequence number identifies the entry.
func (w *WAL) AppendAtomic(ctx context.Context, records []*Record) (uint64, error) {
	if len(records) == 0 {
		return 0, nil
	}
	val, err := encodeBatchValue(records)
	if err != nil {
		return 0, err
	}
	return w.Append(ctx, &Record{Op: OpTypeBatch, Value: val})
}

// BatchRecord frames records as one entry for AppendBatch, so that several
// documents can be logged with one fsync while each group stays all or nothing.
func BatchRecord(records []*Record) (*Record, error) {
	if len(records) == 0 {
		return nil, errors.New("wal: empty batch")
	}
	val, err := encodeBatchValue(records)
	if err != nil {
		return nil, err
	}
	return &Record{Op: OpTypeBatch, Value: val}, nil
}

// Expand returns the records a log entry stands for: the entry itself for a
// Put or Delete, its members (in order) for a batch. Members carry the
// entry's sequence number.
func (r Record) Expand() ([]Record, error) {
	if r.Op != OpTypeBatch {
		return []Record{r}, nil
	}
	return decodeBatchValue(r.Value, r.Seq)
}

// member layout: op(1) keyLen(2) key valLen(4) val
func encodeBatchValue(records []*Record) ([]byte, error) {
	var out []byte
	for _, r := range records {
		if r == nil || (r.Op != OpTypePut && r.Op != OpTypeDelete) {
			return nil, errors.New("wal: atomic batch holds only put/delete records")
		}
		if err := r.Validate(); err != nil {
			return nil, err
		}
		if len(r.Key) > math.MaxUint16 {
			return nil, errors.New("key too large: max 65535 bytes")
		}
		var hdr [7]byte
		hdr[0] = byte(r.Op)
		binary.LittleEndian.PutUint16(hdr[1:], uint16(len(r.Key)))
		binary.LittleEndian.PutUint32(hdr[3:], uint32(len(r.Value)))
		out = append(out, hdr[:]...)
		out = append(out, r.Key...)
		out = append(out, r.Value...)
	}
	return out, nil
}

func decodeBatchValue(b []byte, seq uint64) ([]Record, error) {
	var recs []Record
	for len(b) > 0 {
		if len(b) < 7 {
			return nil, errors.New("wal: truncated batch member")
		}
		op := OpType(b[0])
		kl := int(binary.LittleEndian.Uint16(b[1:]))
		vl := int(binary.LittleEndian.Uint32(b[3:]))
		b = b[7:]
		if kl+vl > len(b) {
			return nil, errors.New("wal: truncated batch member")
		}
		r := Record{Seq: seq, Op: op, Key: append([]byte(nil), b[:kl]...), Value: append([]byte(nil), b[kl:kl+vl]...)}
		if op != OpTypePut && op != OpTypeDelete {
			return nil, errors.New("wal: bad batch member op")
		}
		if err := r.Validate(); err != nil {
			return nil, err
		}
		recs = append(recs, r)
		b = b[kl+vl:]
	}
	return recs, nil
}
