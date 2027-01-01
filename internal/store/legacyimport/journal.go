package legacyimport

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
)

// The journal is a Pebble store keyed by document id. Each value starts with an
// operation byte: a deletion was stored as a live value, because iteration
// skips real Pebble tombstones and the deletion would have been lost. Nothing
// writes this format any more; it is only read, and always read-only.
const (
	opPut    byte = 1
	opDelete byte = 2
)

// Pending reports whether dir holds a journal that has not been imported. A
// missing directory, or one with something else in it, does not.
func Pending(dir string) (bool, error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	desc, err := pebble.Peek(dir, vfs.Default)
	if err != nil {
		return false, fmt.Errorf("legacyimport: %s: %w", dir, err)
	}
	return desc.Exists, nil
}

// Lookup returns the value journalled for id, if the journal in dir holds a
// live one.
func Lookup(dir, id string) ([]byte, bool, error) {
	if pending, err := Pending(dir); err != nil || !pending {
		return nil, false, err
	}
	db, err := openJournal(dir)
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	raw, closer, err := db.Get([]byte(id))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("legacyimport: read journal: %w", err)
	}
	defer closer.Close()
	if len(raw) == 0 || raw[0] != opPut {
		return nil, false, nil
	}
	return append([]byte(nil), raw[1:]...), true, nil
}

// replay calls fn for every journalled entry in key order.
func replay(db *pebble.DB, fn func(key, value []byte, isDelete bool) error) error {
	iter, err := db.NewIter(nil)
	if err != nil {
		return fmt.Errorf("new iterator: %w", err)
	}
	defer iter.Close()
	for valid := iter.First(); valid; valid = iter.Next() {
		raw := iter.Value()
		if len(raw) == 0 || (raw[0] != opPut && raw[0] != opDelete) {
			continue
		}
		key := append([]byte(nil), iter.Key()...)
		value := append([]byte(nil), raw[1:]...)
		if err := fn(key, value, raw[0] == opDelete); err != nil {
			return err
		}
	}
	return iter.Error()
}

func openJournal(dir string) (*pebble.DB, error) {
	db, err := pebble.Open(dir, &pebble.Options{ReadOnly: true, Logger: quietLogger{}})
	if err != nil {
		return nil, fmt.Errorf("legacyimport: open journal: %w", err)
	}
	return db, nil
}

// quietLogger drops Pebble's progress messages, which would otherwise print on
// every open; a fatal error stays visible.
type quietLogger struct{}

func (quietLogger) Infof(string, ...any)              {}
func (quietLogger) Fatalf(format string, args ...any) { log.Fatalf(format, args...) }
