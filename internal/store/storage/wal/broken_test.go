package wal

import (
	"context"
	"errors"
	"syscall"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/fsx"
)

// noCut is a full disk on which the log cannot be cut back either.
type noCut struct {
	*fsx.DiskFull
	on *bool
}

func (n noCut) Truncate(string, int64) error {
	if *n.on {
		return syscall.EIO
	}
	return nil
}

// If a failed append cannot be cut out of the log, later appends must be
// refused: they would land behind torn bytes.
func TestAppendRefusedAfterFailedCutBack(t *testing.T) {
	df := fsx.NewDiskFull(-1)
	on := false
	restore := fsx.SetHooks(noCut{df, &on})
	defer restore()
	w, _ := openTestWAL(t)
	defer w.Close()
	appendKeys(t, w, "a")
	on = true
	df.SetBudget(5)
	rec := &Record{Op: OpTypePut, Key: []byte("refused"), Value: []byte("v")}
	if _, err := w.Append(context.Background(), rec); err == nil {
		t.Fatal("append on a full disk succeeded")
	}
	df.SetBudget(-1)
	if _, err := w.Append(context.Background(), rec); !errors.Is(err, ErrBroken) {
		t.Errorf("Append = %v, want ErrBroken", err)
	}
	if _, err := w.AppendBatch(context.Background(), []*Record{rec}); !errors.Is(err, ErrBroken) {
		t.Errorf("AppendBatch = %v, want ErrBroken", err)
	}
}
