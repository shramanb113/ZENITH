package embedding

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// gatedServer answers in the OpenAI shape, with vector i = {len(text), 1}. It
// refuses any request holding "TOOLONG", and holds every request until open.
type gatedServer struct {
	mu       sync.Mutex
	requests int
	live     int
	peak     int
	release  chan struct{}
	url      string
	openOnce sync.Once
}

func (g *gatedServer) open() { g.openOnce.Do(func() { close(g.release) }) }

func newGatedServer(t *testing.T) *gatedServer {
	t.Helper()
	g := &gatedServer{release: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		g.mu.Lock()
		g.requests++
		g.live++
		g.peak = max(g.peak, g.live)
		g.mu.Unlock()
		defer func() { g.mu.Lock(); g.live--; g.mu.Unlock() }()
		<-g.release
		if strings.Contains(strings.Join(req.Input, " "), "TOOLONG") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var data []map[string]any
		for i, in := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": []float32{float32(len(in)), 1}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(g.open) // before Close, which waits for the handlers
	g.url = srv.URL
	return g
}

func (g *gatedServer) counts() (requests, peak int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.requests, g.peak
}

// queued waits until n texts are waiting for a free request slot.
func queued(t *testing.T, r *Remote, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); r.waiting() != n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waiting texts = %d, want %d", r.waiting(), n)
		}
	}
}

// hold occupies the only request slot, so that what follows has to queue.
func hold(t *testing.T, g *gatedServer, r *Remote, wg *sync.WaitGroup) {
	t.Helper()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := r.EmbedBatch(context.Background(), []string{"first"}); err != nil {
			t.Error(err)
		}
	}()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if n, _ := g.counts(); n == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no request reached the server")
		}
	}
}

// Files are embedded one call each. Waiting calls must share requests, or a
// first index of many small files is one request per file.
func TestRemoteSharesRequestsBetweenCalls(t *testing.T) {
	g := newGatedServer(t)
	r := newAPI(t, RemoteConfig{URL: g.url, Model: "m", Concurrency: 1})
	var wg sync.WaitGroup
	hold(t, g, r, &wg)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			texts := []string{fmt.Sprintf("a%0*d", i+1, 0), fmt.Sprintf("b%0*d", i+30, 0)}
			vecs, err := r.EmbedBatch(context.Background(), texts)
			if err != nil {
				t.Error(err)
				return
			}
			for j, v := range vecs {
				if int(v[0]) != len(texts[j]) {
					t.Errorf("caller %d got another text's vector", i)
				}
			}
		}()
	}
	queued(t, r, 40)
	g.open()
	wg.Wait()
	if n, _ := g.counts(); n != 2 {
		t.Errorf("requests = %d, want 2: the first, then one holding all that waited", n)
	}
}

func TestRemoteSendsBatchesAtTheSameTime(t *testing.T) {
	g := newGatedServer(t)
	r := newAPI(t, RemoteConfig{URL: g.url, Model: "m", BatchSize: 2, Concurrency: 3})
	done := make(chan error, 1)
	go func() {
		_, err := r.EmbedBatch(context.Background(), []string{"a", "b", "c", "d", "e", "f", "g", "h"})
		done <- err
	}()
	queued(t, r, 2) // three batches of two are out, one waits
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, peak := g.counts(); peak == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("three requests were never in flight together")
		}
	}
	g.open()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n, peak := g.counts(); n != 4 || peak != 3 {
		t.Errorf("requests = %d, peak = %d, want 4 and 3", n, peak)
	}
}

func TestRemoteRefusedTextFailsOnlyItsCaller(t *testing.T) {
	g := newGatedServer(t)
	r := newAPI(t, RemoteConfig{URL: g.url, Model: "m", Concurrency: 1})
	var wg sync.WaitGroup
	hold(t, g, r, &wg)
	errs := make([]error, 3)
	for i, text := range []string{"fine", "TOOLONG", "also fine"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = r.EmbedBatch(context.Background(), []string{text})
		}()
	}
	queued(t, r, 3)
	g.open()
	wg.Wait()
	if errs[0] != nil || errs[1] == nil || errs[2] != nil {
		t.Errorf("errors = %v, want only the second caller to fail", errs)
	}
}

func TestRemoteCancelledCallerLeavesTheOthers(t *testing.T) {
	g := newGatedServer(t)
	r := newAPI(t, RemoteConfig{URL: g.url, Model: "m", Concurrency: 1})
	var wg sync.WaitGroup
	hold(t, g, r, &wg)
	ctx, cancel := context.WithCancel(context.Background())
	gone, kept := make(chan error, 1), make(chan error, 1)
	go func() { _, err := r.EmbedBatch(ctx, []string{"leaves"}); gone <- err }()
	go func() { _, err := r.EmbedBatch(context.Background(), []string{"stays"}); kept <- err }()
	queued(t, r, 2)
	cancel()
	if err := <-gone; err == nil {
		t.Error("a cancelled call returned no error")
	}
	g.open()
	if err := <-kept; err != nil {
		t.Errorf("the other call failed: %v", err)
	}
	wg.Wait()
}
