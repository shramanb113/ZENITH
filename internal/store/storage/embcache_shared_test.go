package storage

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestHoldCache is not a test of its own: run with ZENITH_HOLD_CACHE set, it is
// the other process that has the cache open until its stdin closes.
func TestHoldCache(t *testing.T) {
	dir := os.Getenv("ZENITH_HOLD_CACHE")
	if dir == "" {
		t.Skip("helper for TestSharedCacheAcrossProcesses")
	}
	c, err := OpenEmbeddingCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.PutEmbedding([]byte("theirs"), []float32{1}); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("holding\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// holdCache starts a process that keeps the cache in dir open; the returned
// func makes it close and exit.
func holdCache(t *testing.T, dir string) (stop func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHoldCache$")
	cmd.Env = append(os.Environ(), "ZENITH_HOLD_CACHE="+dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := false
	stop = func() {
		if !done {
			done = true
			in.Close()
			_, _ = io.Copy(io.Discard, out)
			if err := cmd.Wait(); err != nil {
				t.Errorf("holder: %v", err)
			}
		}
	}
	t.Cleanup(stop)
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "holding\n" {
		t.Fatalf("holder said %q, %v", line, err)
	}
	return stop
}

func TestSharedCacheAcrossProcesses(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "embcache")
	stop := holdCache(t, dir)

	c := NewSharedEmbeddingCache(dir)
	defer c.Close()
	c.retry = 10 * time.Millisecond

	// Locked by the other process: a miss and a dropped write, neither an error
	// nor a wait.
	start := time.Now()
	for range 50 {
		if _, ok := c.GetEmbedding([]byte("theirs")); ok {
			t.Fatal("read a cache another process holds")
		}
		if err := c.PutEmbedding([]byte("mine"), []float32{2}); err != nil {
			t.Fatalf("put while locked: %v", err)
		}
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("a locked cache held the caller up for %v", d)
	}

	// Once it is free, it is used.
	stop()
	time.Sleep(20 * time.Millisecond)
	if v, ok := c.GetEmbedding([]byte("theirs")); !ok || v[0] != 1 {
		t.Fatalf("after the other process left: %v %v", v, ok)
	}
}

func TestSharedCacheLetsGoWhenIdle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "embcache")
	c := NewSharedEmbeddingCache(dir)
	defer c.Close()
	c.idle = 50 * time.Millisecond
	if err := c.PutEmbedding([]byte("k"), []float32{3}); err != nil {
		t.Fatal(err)
	}

	var other *EmbeddingCache
	var err error
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if other, err = OpenEmbeddingCache(dir); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("an idle cache was never released: %v", err)
		}
	}
	if v, ok := other.GetEmbedding([]byte("k")); !ok || v[0] != 3 {
		t.Fatalf("the released entry: %v %v", v, ok)
	}
	other.Close()

	// Release lets go at once, and the next use opens it again.
	c.idle = time.Hour
	if _, ok := c.GetEmbedding([]byte("k")); !ok {
		t.Fatal("not reopened after an idle close")
	}
	c.Release()
	if other, err = OpenEmbeddingCache(dir); err != nil {
		t.Fatalf("after Release: %v", err)
	}
	other.Close()

	c.Close()
	if _, ok := c.GetEmbedding([]byte("k")); ok {
		t.Fatal("a closed cache answered")
	}
}
