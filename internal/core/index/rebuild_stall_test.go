package index

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Searches must go on while an add makes the FST and the ANN graph be rebuilt.
func TestSearchDuringRebuildIsNotStalled(t *testing.T) {
	if raceEnabled {
		t.Skip("a latency measurement over 20,000 documents: meaningless and very slow under -race")
	}
	if testing.Short() {
		t.Skip("builds a large graph")
	}
	const n = 20_000
	ctx := context.Background()
	docs := bagDocs(n, 3)
	for i := range docs { // a large vocabulary makes the FST build slow
		var b strings.Builder
		for j := range 8 {
			fmt.Fprintf(&b, " u%dq%dz", i, j)
		}
		docs[i].Text += b.String()
	}
	e := newBagEngine(n) // the last document crosses the threshold
	if err := e.AddBatch(ctx, docs[:n-1]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Search(ctx, "w001x w002x"); err != nil { // builds the FST
		t.Fatal(err)
	}

	var stop atomic.Bool
	var mu sync.Mutex
	var took []time.Duration
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; !stop.Load(); i++ {
				start := time.Now()
				if _, err := e.Search(ctx, fmt.Sprintf("w%03dx w%03dx", (i+w*97)%400, i/400%400)); err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				took = append(took, time.Since(start))
				mu.Unlock()
			}
		}()
	}
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	if err := e.AddBatch(ctx, docs[n-1:]); err != nil {
		t.Fatal(err)
	}
	addTook := time.Since(start)
	for !e.ANNActive() {
		time.Sleep(time.Millisecond)
	}
	ready := time.Since(start)
	time.Sleep(500 * time.Millisecond)
	stop.Store(true)
	wg.Wait()

	slices.Sort(took)
	pct := func(p float64) time.Duration { return took[int(p*float64(len(took)-1))] }
	t.Logf("add %v, graph ready %v; %d searches: p50 %v p99 %v p99.9 %v max %v",
		addTook, ready, len(took), pct(0.5), pct(0.99), pct(0.999), took[len(took)-1])
	// The one search that builds the new FST waits for it; no other may.
	if p := took[max(len(took)-5, 0)]; p > time.Second {
		t.Errorf("searches stalled: fifth slowest took %v", p)
	}
}

// Changes made while the graph is being built are in it once it is installed.
func TestANN_BackgroundBuildKeepsLaterChanges(t *testing.T) {
	ctx := context.Background()
	docs := bagDocs(3000, 4)
	e := newBagEngine(2000)
	if err := e.AddBatch(ctx, docs[:1999]); err != nil {
		t.Fatal(err)
	}
	if err := e.AddBatch(ctx, docs[1999:2000]); err != nil { // starts the build
		t.Fatal(err)
	}
	if err := e.AddBatch(ctx, docs[2000:]); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		if err := e.Remove(ctx, docs[i*7].ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Add(ctx, docs[1].ID, "replaced text w001x"); err != nil {
		t.Fatal(err)
	}
	e.WaitANN()

	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.ann == nil || e.ann.Len() != e.vectorCount() {
		t.Fatalf("graph = %v, vectors = %d", e.ann != nil, e.vectorCount())
	}
	missing := 0
	e.eachVector(func(id uint64, v []uint16) bool {
		hits := e.ann.Search(Float16ToFloats(v), 5, 200, nil)
		if len(hits) == 0 || hits[0].Score < 0.99 {
			missing++
		}
		return true
	})
	if missing > e.vectorCount()/100 {
		t.Fatalf("%d of %d vectors are not found in the graph", missing, e.vectorCount())
	}
}
