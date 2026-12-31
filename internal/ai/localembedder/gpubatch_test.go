package localembedder

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
)

func echoRun(sizes *[]int, mu *sync.Mutex, gate <-chan struct{}) func([]string) ([][]float32, error) {
	return func(texts []string) ([][]float32, error) {
		<-gate
		mu.Lock()
		*sizes = append(*sizes, len(texts))
		mu.Unlock()
		out := make([][]float32, len(texts))
		for i, s := range texts {
			n, _ := strconv.Atoi(s)
			out[i] = []float32{float32(n)}
		}
		return out, nil
	}
}

func TestBatcherFillsBatchesAcrossCallers(t *testing.T) {
	var mu sync.Mutex
	var sizes []int
	gate := make(chan struct{})
	b := newBatcher(8, echoRun(&sizes, &mu, gate))

	var wg sync.WaitGroup
	for c := range 10 { // ten callers of three texts each
		wg.Add(1)
		go func() {
			defer wg.Done()
			in := []string{strconv.Itoa(c * 100), strconv.Itoa(c*100 + 1), strconv.Itoa(c*100 + 2)}
			out, err := b.embed(context.Background(), in)
			if err != nil {
				t.Error(err)
				return
			}
			for i, v := range out {
				if int(v[0]) != c*100+i {
					t.Errorf("caller %d text %d got %v", c, i, v)
				}
			}
		}()
	}
	for b.queued()+b.inRun() < 30 {
	}
	close(gate)
	wg.Wait()

	full := 0
	for _, n := range sizes {
		if n > 8 {
			t.Fatalf("batch of %d, limit 8", n)
		}
		if n == 8 {
			full++
		}
	}
	if full < 2 || len(sizes) > 6 {
		t.Errorf("batch sizes %v: texts were not shared between callers", sizes)
	}
}

func TestBatcherReportsErrors(t *testing.T) {
	boom := errors.New("boom")
	b := newBatcher(4, func([]string) ([][]float32, error) { return nil, boom })
	if _, err := b.embed(context.Background(), []string{"a", "b"}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestBatcherHonoursCancel(t *testing.T) {
	var mu sync.Mutex
	var sizes []int
	gate := make(chan struct{})
	defer close(gate)
	b := newBatcher(4, echoRun(&sizes, &mu, gate))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.embed(ctx, []string{"1"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
