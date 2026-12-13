package zenith

import (
	"context"
	"errors"
	"fmt"
	"sort"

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
			return fmt.Errorf("zenith: attrs for %q: %w", id, err)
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
	defer func() {
		if r := recover(); r != nil {
			db.closed.Store(true)
			err = fmt.Errorf("zenith: internal error: %v", r)
		}
	}()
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
	if db.opts.readOnly {
		return ErrReadOnly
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

// RemoveByPrefix deletes every document whose id starts with prefix, as one
// atomic batch, and returns how many it removed. It exists for files stored as
// several chunk documents ("<file>#p1#c0", ...): dropping the file means
// dropping all of them. An empty prefix is refused, since it would match
// everything.
func (db *DB) RemoveByPrefix(ctx context.Context, prefix string) (n int, err error) {
	if db == nil {
		return 0, errors.New("zenith: RemoveByPrefix called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			db.closed.Store(true)
			n, err = 0, fmt.Errorf("zenith: internal error: %v", r)
		}
	}()
	if prefix == "" {
		return 0, fmt.Errorf("%w: empty prefix would remove every document", ErrInvalidOption)
	}
	if db.closed.Load() {
		return 0, ErrClosed
	}
	db.mu.RLock()
	ids := db.engine.IDsWithPrefix(prefix)
	db.mu.RUnlock()
	if len(ids) == 0 {
		return 0, nil
	}
	if err := db.RemoveBatch(ctx, ids); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// IDs lists the ids of the live documents that start with prefix ("" for all),
// sorted. Use it to see what an index holds, for example to find the documents
// of files that no longer exist.
func (db *DB) IDs(prefix string) (out []string) {
	if db == nil || db.closed.Load() {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			db.closed.Store(true)
			out = nil
		}
	}()
	db.mu.RLock()
	ids := db.engine.IDsWithPrefix(prefix)
	db.mu.RUnlock()
	sort.Strings(ids)
	return ids
}
