package wal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// A damaged record in the middle of the log is not a torn tail: the records
// after it were acknowledged and must survive, and the original must be kept.
func TestMidLogDamageKeepsLaterRecords(t *testing.T) {
	for name, at := range map[string]int{"body": 20, "length": 5} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "x.wal")
			w, _, err := OpenWAL(path, WALConfig{SyncMode: SyncAlways})
			if err != nil {
				t.Fatal(err)
			}
			var third int
			for i := range 10 {
				if i == 2 {
					third = int(w.Size())
				}
				r := &Record{Op: OpTypePut, Key: []byte(fmt.Sprint(i)), Value: []byte("some document text")}
				if _, err := w.Append(context.Background(), r); err != nil {
					t.Fatal(err)
				}
			}
			w.Close()
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			b[third+at] ^= 0x04
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}

			for _, open := range []string{"first", "second"} {
				w, recs, err := OpenWAL(path, WALConfig{SyncMode: SyncAlways})
				if err != nil {
					t.Fatalf("%s open: %v", open, err)
				}
				w.Close()
				if len(recs) != 9 {
					t.Fatalf("%s open: %d records, want 9", open, len(recs))
				}
			}
			kept, err := os.ReadFile(path + ".damaged-1")
			if err != nil || string(kept) != string(b) {
				t.Fatalf("original not kept: %v", err)
			}
			if _, err := os.Stat(path + ".damaged-2"); err == nil {
				t.Fatal("the repaired log was still seen as damaged")
			}
		})
	}
}
