package main

import (
	"context"
	"io"
	"testing"
	"time"
)

// SIGTERM cancels the context while the client still holds stdin open.
func TestRunStopsWhenCancelled(t *testing.T) {
	in, _ := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	s := &server{name: "t", version: "0"}
	go func() { done <- s.run(ctx, in, io.Discard) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still reading stdin after being told to stop")
	}
}
