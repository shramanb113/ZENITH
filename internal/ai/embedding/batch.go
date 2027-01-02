package embedding

// batch.go — sharing requests. Indexing embeds one file per call, so without
// this a repository of small files is one request per file, a few at a time.
// A request is sent as soon as a slot is free; texts that arrive meanwhile
// wait and leave together, so a lone call is never delayed.

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/shramanb113/ZENITH/internal/ingest/chunk"

	"github.com/shramanb113/ZENITH/internal/panics"
)

type embedCall struct {
	ctx  context.Context
	out  [][]float32
	left int
	err  error
	done chan struct{}
}

// finish ends a call once; the lock is held.
func (c *embedCall) finish(err error) {
	select {
	case <-c.done:
	default:
		c.err = err
		close(c.done)
	}
}

func (c *embedCall) over() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

type embedJob struct {
	text   string
	tokens int
	i      int
	call   *embedCall
}

type flight struct {
	jobs   []embedJob
	cancel context.CancelFunc
}

type batcher struct {
	mu      sync.Mutex
	queue   []embedJob
	flights map[*flight]struct{}
}

// waiting is how many texts are queued for a free request slot.
func (r *Remote) waiting() int {
	r.q.mu.Lock()
	defer r.q.mu.Unlock()
	return len(r.q.queue)
}

// submit embeds inputs, sharing requests with other callers.
func (r *Remote) submit(ctx context.Context, inputs []string) ([][]float32, error) {
	c := &embedCall{ctx: ctx, out: make([][]float32, len(inputs)), left: len(inputs), done: make(chan struct{})}
	if len(inputs) == 0 {
		return c.out, nil
	}
	r.q.mu.Lock()
	for i, t := range inputs {
		r.q.queue = append(r.q.queue, embedJob{text: t, tokens: chunk.Estimate(t), i: i, call: c})
	}
	r.sendQueued()
	r.q.mu.Unlock()

	select {
	case <-c.done:
	case <-ctx.Done():
		r.q.mu.Lock()
		c.finish(r.errorf("%w", ctx.Err()))
		r.dropFinished()
		r.q.mu.Unlock()
	}
	if c.err != nil {
		return nil, c.err
	}
	return c.out, nil
}

// dropFinished removes the queued texts of finished calls, and abandons a
// request nobody waits for. The lock is held.
func (r *Remote) dropFinished() {
	kept := r.q.queue[:0]
	for _, j := range r.q.queue {
		if !j.call.over() {
			kept = append(kept, j)
		}
	}
	clear(r.q.queue[len(kept):])
	r.q.queue = kept
	for f := range r.q.flights {
		wanted := false
		for _, j := range f.jobs {
			wanted = wanted || !j.call.over()
		}
		if !wanted {
			f.cancel()
		}
	}
}

// sendQueued starts requests while there are free slots. The lock is held.
func (r *Remote) sendQueued() {
	for len(r.q.flights) < r.slots && len(r.q.queue) > 0 {
		n, tokens := 0, 0
		for n < len(r.q.queue) && n < r.batch && (n == 0 || tokens+r.q.queue[n].tokens <= maxRequestTokens) {
			tokens += r.q.queue[n].tokens
			n++
		}
		jobs := append([]embedJob(nil), r.q.queue[:n]...)
		r.q.queue = r.q.queue[n:]
		// The request serves several callers, so no one caller's context ends it.
		ctx, cancel := context.WithCancel(context.WithoutCancel(jobs[0].call.ctx))
		f := &flight{jobs: jobs, cancel: cancel}
		if r.q.flights == nil {
			r.q.flights = map[*flight]struct{}{}
		}
		r.q.flights[f] = struct{}{}
		go r.fly(ctx, f)
	}
}

func (r *Remote) fly(ctx context.Context, f *flight) {
	defer f.cancel()
	// settle ends the flight and fills the slot it leaves.
	settle := func(vecs [][]float32, err error) {
		r.q.mu.Lock()
		defer r.q.mu.Unlock()
		deliver(f.jobs, vecs, err)
		delete(r.q.flights, f)
		r.dropFinished()
		r.sendQueued()
	}
	defer panics.Recover("embedding: request", func(err error) { settle(nil, r.errorf("%w", err)) })
	vecs, status, err := r.request(ctx, texts(f.jobs))
	// A refusal of the content is one text's fault: ask again caller by caller,
	// so that it does not fail the files that shared the request.
	if status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge {
		if parts := byCall(f.jobs); len(parts) > 1 {
			for _, part := range parts {
				v, _, e := r.request(ctx, texts(part))
				func() {
					r.q.mu.Lock()
					defer r.q.mu.Unlock()
					deliver(part, v, e)
				}()
			}
			vecs, err = nil, errors.New("delivered")
		}
	}
	settle(vecs, err)
}

// deliver hands each caller its vectors, or the error. A call already finished
// keeps what it was told. The lock is held.
func deliver(jobs []embedJob, vecs [][]float32, err error) {
	for k, j := range jobs {
		if j.call.over() {
			continue
		}
		if err != nil {
			j.call.finish(err)
			continue
		}
		j.call.out[j.i] = vecs[k]
		if j.call.left--; j.call.left == 0 {
			j.call.finish(nil)
		}
	}
}

func texts(jobs []embedJob) []string {
	out := make([]string, len(jobs))
	for i, j := range jobs {
		out[i] = j.text
	}
	return out
}

// byCall splits jobs by the call they belong to; a call's jobs are adjacent.
func byCall(jobs []embedJob) [][]embedJob {
	var parts [][]embedJob
	from := 0
	for i := 1; i <= len(jobs); i++ {
		if i == len(jobs) || jobs[i].call != jobs[from].call {
			parts = append(parts, jobs[from:i])
			from = i
		}
	}
	return parts
}
