package zenith_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// hangingServer is an Ollama-shaped server that holds every request whose
// input matches the current predicate until the test ends.
type hangingServer struct {
	url     string
	mu      sync.Mutex
	match   func(input string) bool
	release chan struct{}
	held    chan struct{} // one value per request that started to hang
	once    sync.Once
}

// free lets every held request answer.
func (h *hangingServer) free() { h.once.Do(func() { close(h.release) }) }

func startHanging(t *testing.T) *hangingServer {
	t.Helper()
	h := &hangingServer{release: make(chan struct{}), held: make(chan struct{}, 100)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		h.mu.Lock()
		match := h.match
		h.mu.Unlock()
		for _, in := range req.Input {
			if match != nil && match(in) {
				h.held <- struct{}{}
				select {
				case <-h.release:
				case <-r.Context().Done():
				}
				break
			}
		}
		out := make([][]float32, len(req.Input))
		for i := range out {
			out[i] = []float32{1, 2, 3, 4}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
	}))
	h.url = srv.URL
	t.Cleanup(srv.Close)
	t.Cleanup(h.free) // runs first
	return h
}

func (h *hangingServer) hang(match func(string) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.match = match
}

func (h *hangingServer) waitHeld(t *testing.T) {
	t.Helper()
	select {
	case <-h.held:
	case <-time.After(10 * time.Second):
		t.Fatal("no request reached the server")
	}
}

func within(t *testing.T, d time.Duration, what string, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		t.Fatalf("%s did not return within %v", what, d)
		return nil
	}
}

func isQuery(s string) bool { return strings.Contains(s, "zzquery") }

// neitherDocNorQuery matches the relevance calibration sentences.
func isProbe(s string) bool { return !strings.Contains(s, "alpha") && !isQuery(s) }

func TestRemoteHungSearchDoesNotBlockWritesOrClose(t *testing.T) {
	for name, match := range map[string]func(string) bool{"query": isQuery, "calibration": isProbe} {
		for _, call := range []string{"search", "retrieve"} {
			t.Run(name+"/"+call, func(t *testing.T) {
				h := startHanging(t)
				db := openWithOllama(t, ":memory:", h.url)
				ctx := context.Background()
				if err := db.Add(ctx, "a", "alpha document"); err != nil {
					t.Fatal(err)
				}
				h.hang(match)
				go func() {
					if call == "search" {
						_, _ = db.Search(ctx, "alpha zzquery")
					} else {
						_, _ = db.Retrieve(ctx, "alpha zzquery", zenith.RetrieveOptions{})
					}
				}()
				h.waitHeld(t)
				if err := within(t, 5*time.Second, "Delete", func() error { return db.Delete(ctx, "a") }); err != nil {
					t.Fatal(err)
				}
				if err := within(t, 5*time.Second, "Close", db.Close); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestRemoteHungSearchHonoursCancellation(t *testing.T) {
	for name, match := range map[string]func(string) bool{"query": isQuery, "calibration": isProbe} {
		t.Run(name, func(t *testing.T) {
			h := startHanging(t)
			db := openWithOllama(t, ":memory:", h.url)
			defer db.Close()
			if err := db.Add(context.Background(), "a", "alpha document"); err != nil {
				t.Fatal(err)
			}
			h.hang(match)
			search := func(timeout time.Duration) error {
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				defer cancel()
				_, err := db.Search(ctx, "alpha zzquery")
				return err
			}
			// A second caller of the same query must give up on its own
			// deadline, not wait for the first one's.
			first := make(chan error, 1)
			go func() { first <- search(8 * time.Second) }()
			h.waitHeld(t)
			err := within(t, 4*time.Second, "second search", func() error { return search(300 * time.Millisecond) })
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("second search: %v, want deadline exceeded", err)
			}
			if err := within(t, 12*time.Second, "first search", func() error { return <-first }); err == nil {
				t.Error("first search succeeded against a hung server")
			}
		})
	}
}

// Once the server answers again, relevance is calibrated by a later search.
func TestRemoteRelevanceRecoversAfterCancelledCalibration(t *testing.T) {
	h := startHanging(t)
	db := openWithOllama(t, ":memory:", h.url)
	defer db.Close()
	for i := 0; i < 60; i++ { // past the corpus-noise threshold
		if err := db.Add(context.Background(), fmt.Sprint(i), fmt.Sprintf("alpha document %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	h.hang(isProbe)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := db.Search(ctx, "alpha zzquery"); err == nil {
		t.Fatal("search succeeded without calibration")
	}
	h.hang(nil)
	res, err := db.Search(context.Background(), "alpha zzquery")
	if err != nil || len(res) == 0 {
		t.Fatalf("after recovery: %d results, %v", len(res), err)
	}
}
