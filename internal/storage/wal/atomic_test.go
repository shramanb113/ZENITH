package wal

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAppendAtomic_RoundTripsThroughReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wal")
	cfg := WALConfig{SyncMode: SyncAlways, Dir: filepath.Dir(path)}
	w, _, err := OpenWAL(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := w.Append(ctx, &Record{Op: OpTypePut, Key: []byte("solo"), Value: []byte("v")}); err != nil {
		t.Fatal(err)
	}
	_, err = w.AppendAtomic(ctx, []*Record{
		{Op: OpTypePut, Key: []byte("a"), Value: []byte("1")},
		{Op: OpTypeDelete, Key: []byte("b")},
		{Op: OpTypePut, Key: []byte("c"), Value: []byte("3")},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = w.Close()

	w2, recs, err := OpenWAL(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()
	var flat []Record
	for _, r := range recs {
		ex, err := r.Expand()
		if err != nil {
			t.Fatal(err)
		}
		flat = append(flat, ex...)
	}
	want := []struct {
		op  OpType
		key string
		val string
	}{{OpTypePut, "solo", "v"}, {OpTypePut, "a", "1"}, {OpTypeDelete, "b", ""}, {OpTypePut, "c", "3"}}
	if len(flat) != len(want) {
		t.Fatalf("got %d records, want %d", len(flat), len(want))
	}
	for i, w := range want {
		g := flat[i]
		if g.Op != w.op || string(g.Key) != w.key || string(g.Value) != w.val {
			t.Fatalf("record %d = %v %q %q, want %v %q %q", i, g.Op, g.Key, g.Value, w.op, w.key, w.val)
		}
	}
}

func TestAppendAtomic_RejectsNestedBatch(t *testing.T) {
	w, _, err := OpenWAL(filepath.Join(t.TempDir(), "a.wal"), WALConfig{SyncMode: SyncAlways})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.AppendAtomic(context.Background(), []*Record{{Op: OpTypeBatch}}); err == nil {
		t.Fatal("nested batch accepted")
	}
}
