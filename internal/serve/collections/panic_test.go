package collections

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// The sweeps run on goroutines of their own, and choose what to close under
// the manager's lock.
func TestAPanicInASweepLeavesTheManagerUsable(t *testing.T) {
	var broken atomic.Bool
	var calls atomic.Int64
	m, err := New(Config{Root: t.TempDir(), Now: func() time.Time {
		if broken.Load() {
			calls.Add(1)
			panic("clock")
		}
		return time.Now()
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.CloseAll()
	if _, _, err := m.Create("docs", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	broken.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx, time.Millisecond) }()
	for i := 0; calls.Load() < 2 && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	broken.Store(false)
	if calls.Load() < 2 {
		t.Fatalf("the sweep ran %d times", calls.Load())
	}
	if _, open := m.Counts(); open != 1 {
		t.Errorf("open = %d", open)
	}
}
