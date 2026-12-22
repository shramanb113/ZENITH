package wal

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestBatchRecord_InAppendBatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wal")
	cfg := WALConfig{SyncMode: SyncAlways, Dir: filepath.Dir(path)}
	w, _, err := OpenWAL(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	group := func(keys ...string) *Record {
		var recs []*Record
		for _, k := range keys {
			recs = append(recs, &Record{Op: OpTypePut, Key: []byte(k), Value: []byte("v-" + k)})
		}
		r, err := BatchRecord(recs)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	_, err = w.AppendBatch(context.Background(), []*Record{
		group("a0", "a1"), {Op: OpTypePut, Key: []byte("solo"), Value: []byte("s")}, group("b0", "b1", "b2"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	keys := func() []string {
		w, recs, err := OpenWAL(path, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		var out []string
		for _, r := range recs {
			ex, err := r.Expand()
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ex {
				out = append(out, string(m.Key))
			}
		}
		return out
	}
	if got, want := keys(), "a0 a1 solo b0 b1 b2"; join(got) != want {
		t.Fatalf("replay = %q, want %q", join(got), want)
	}

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, st.Size()-3); err != nil {
		t.Fatal(err)
	}
	if got, want := join(keys()), "a0 a1 solo"; got != want {
		t.Fatalf("after a torn tail = %q, want %q", got, want)
	}

	if _, err := BatchRecord(nil); err == nil {
		t.Fatal("an empty group was accepted")
	}
}

func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += " "
		}
		out += v
	}
	return out
}
