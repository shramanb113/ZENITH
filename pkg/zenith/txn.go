package zenith

import (
	"context"
	"errors"
	"fmt"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/store/storage/wal"
)

// AddTransaction indexes every document in docs or none of them.
func (db *DB) AddTransaction(ctx context.Context, docs map[string]string) error {
	return db.addDocs(ctx, docs, nil, true)
}

// AddTransactionWithAttrs is AddTransaction plus per-document attributes keyed
// by id. A document without an entry is indexed with no attributes. Invalid
// attributes fail the whole transaction before anything is written.
func (db *DB) AddTransactionWithAttrs(ctx context.Context, docs map[string]string, attrs map[string]Attrs) error {
	converted := make(map[string]index.Attrs, len(attrs))
	for id, a := range attrs {
		ia, err := toIndexAttrs(a)
		if err != nil {
			return fmt.Errorf("attrs for %q: %w", id, err)
		}
		converted[id] = ia
	}
	return db.addDocs(ctx, docs, converted, true)
}

// RemoveBatch deletes every id in ids or none of them. Ids that do not exist
// are ignored.
func (db *DB) RemoveBatch(ctx context.Context, ids []string) (err error) {
	if db == nil {
		return errors.New("zenith: RemoveBatch called on nil DB")
	}
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if id == "" {
			return ErrInvalidID
		}
	}

	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed.Load() {
		return ErrClosed
	}

	if db.docWAL != nil {
		recs := make([]*wal.Record, len(ids))
		for i, id := range ids {
			recs[i] = &wal.Record{Op: wal.OpTypeDelete, Key: []byte(id)}
		}
		if _, err = db.docWAL.AppendAtomic(ctx, recs); err != nil {
			return fmt.Errorf("zenith: wal: %w", err)
		}
	}
	for _, id := range ids {
		if err = db.engine.Remove(ctx, id); err != nil {
			return fmt.Errorf("zenith: %w", err)
		}
	}
	db.checkpointIfWALTooLarge()
	return nil
}
