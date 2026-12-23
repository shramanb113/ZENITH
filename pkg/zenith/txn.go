package zenith

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/index"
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
		ia, err := callerAttrs(a)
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
		if _, part := isPart(id); part {
			return fmt.Errorf("%w: %q names part of a document; delete the document", ErrInvalidID, id)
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

	var stored []string
	for _, id := range ids {
		if at := db.storedIDs(id); len(at) > 0 {
			stored = append(stored, at...)
		} else {
			stored = append(stored, id)
		}
	}
	slices.Sort(stored)
	return db.removeLocked(ctx, slices.Compact(stored))
}

// RemoveByPrefix deletes every document whose id starts with prefix, as one
// atomic batch, and returns how many it removed. It exists for files stored as
// several chunk documents ("<file>#p1#c0", ...): dropping the file means
// dropping all of them. The prefix is matched against document ids only, never
// against the ids of the parts a long document is stored in. An empty prefix is
// refused, since it would match everything.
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
	if strings.Contains(prefix, "||") {
		return 0, fmt.Errorf("%w: a prefix cannot contain \"||\"", ErrInvalidOption)
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed.Load() {
		return 0, ErrClosed
	}
	if db.opts.readOnly {
		return 0, ErrReadOnly
	}
	ids := slices.DeleteFunc(db.engine.IDsWithPrefix(prefix), func(id string) bool {
		ref, part := isPart(id)
		return part && !strings.HasPrefix(ref.Doc, prefix)
	})
	if len(ids) == 0 {
		return 0, nil
	}
	slices.Sort(ids)
	n = len(documentIDs(ids, ""))
	if err := db.removeLocked(ctx, ids); err != nil {
		return 0, err
	}
	return n, nil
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
	return documentIDs(ids, prefix)
}
