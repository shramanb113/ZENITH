// Package legacytest writes journals in the retired Pebble format, for tests
// of the code that still reads them. The product never writes one.
package legacytest

import (
	"testing"

	"github.com/cockroachdb/pebble"
)

// Entry is one journalled key. Value is the stored bytes, operation byte
// included.
type Entry struct {
	Key   string `json:"key"`
	Value []byte `json:"value"`
}

// Put is a journalled add of value under id.
func Put(id string, value []byte) Entry {
	return Entry{Key: id, Value: append([]byte{1}, value...)}
}

// Delete is a journalled deletion of id.
func Delete(id string) Entry { return Entry{Key: id, Value: []byte{2}} }

// Write stores entries in a journal at dir, creating it if needed.
func Write(t testing.TB, dir string, entries ...Entry) {
	t.Helper()
	db, err := pebble.Open(dir, &pebble.Options{Logger: quiet{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := db.Set([]byte(e.Key), e.Value, pebble.Sync); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

type quiet struct{}

func (quiet) Infof(string, ...any)      {}
func (quiet) Fatalf(f string, a ...any) { panic(f) }
