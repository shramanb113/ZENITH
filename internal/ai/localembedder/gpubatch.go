package localembedder

// gpubatch.go — a GPU pays off only when many texts go to it at once, and
// indexing hands over one file's passages at a time. The batcher collects texts
// from every caller and runs them in full batches from a single goroutine,
// which a DirectML session also needs: it cannot run twice at once.

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/shramanb113/ZENITH/internal/ai/modelspec"

	"github.com/shramanb113/ZENITH/internal/panics"
)

// gpuModelID is the model the GPU folder holds a copy of.
const gpuModelID = modelspec.DefaultID

type batchCall struct {
	ctx  context.Context
	out  [][]float32
	left int
	err  error
	done chan struct{}
}

type batchJob struct {
	text string
	i    int
	call *batchCall
}

type textBatcher struct {
	size    int
	run     func(texts []string) ([][]float32, error)
	mu      sync.Mutex
	queue   []batchJob
	running int // texts taken from the queue and not yet answered
	busy    bool
}

func newBatcher(size int, run func([]string) ([][]float32, error)) *textBatcher {
	return &textBatcher{size: size, run: run}
}

func (b *textBatcher) queued() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.queue) }
func (b *textBatcher) inRun() int  { b.mu.Lock(); defer b.mu.Unlock(); return b.running }

// embed returns the vectors of texts, run together with other callers' texts.
func (b *textBatcher) embed(ctx context.Context, texts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := &batchCall{ctx: ctx, out: make([][]float32, len(texts)), left: len(texts), done: make(chan struct{})}
	if len(texts) == 0 {
		return c.out, nil
	}
	b.mu.Lock()
	for i, t := range texts {
		b.queue = append(b.queue, batchJob{text: t, i: i, call: c})
	}
	if !b.busy {
		b.busy = true
		go b.work()
	}
	b.mu.Unlock()

	select {
	case <-c.done:
		if c.err != nil {
			return nil, c.err
		}
		return c.out, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// guardedRun is run, with a panic answered to the callers of this batch.
func (b *textBatcher) guardedRun(texts []string) (vecs [][]float32, err error) {
	defer panics.Recover("localembedder: GPU batch", func(perr error) { err = perr })
	return b.run(texts)
}

// work runs batches until the queue is empty. It takes a few batches' worth at
// once and orders them by length, so that short texts are not padded to the
// length of long ones.
func (b *textBatcher) work() {
	for {
		b.mu.Lock()
		var jobs []batchJob
		n := 0
		for n < len(b.queue) && len(jobs) < b.size*4 {
			if b.queue[n].call.ctx.Err() == nil {
				jobs = append(jobs, b.queue[n])
			}
			n++
		}
		b.queue = b.queue[n:]
		b.running = len(jobs)
		if len(jobs) == 0 {
			b.busy = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()

		slices.SortStableFunc(jobs, func(x, y batchJob) int { return cmp.Compare(len(x.text), len(y.text)) })
		for part := range slices.Chunk(jobs, b.size) {
			texts := make([]string, len(part))
			for i, j := range part {
				texts[i] = j.text
			}
			vecs, err := b.guardedRun(texts)
			for i, j := range part {
				// Only this goroutine writes a call, so it needs no lock.
				c := j.call
				if c.left == 0 {
					continue
				}
				if err != nil {
					c.err, c.left = err, 0
					close(c.done)
					continue
				}
				c.out[j.i] = vecs[i]
				if c.left--; c.left == 0 {
					close(c.done)
				}
			}
		}
	}
}
