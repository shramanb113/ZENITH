package capi

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A job follows one long call, so that a wrapper can show how far it is and
// stop it without the C ABI needing callbacks: job_start, then the call with
// "job" set, with job_status and job_cancel from another thread, then job_end.
type job struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu               sync.Mutex
	done, total, seq int
}

var (
	jobs    sync.Map // int64 -> *job
	lastJob atomic.Int64
)

func startJob() int64 {
	j := &job{}
	ctx, cancel := context.WithCancel(context.Background())
	j.cancel = cancel
	j.ctx = zenith.ContextWithProgress(ctx, func(done, total int) {
		j.mu.Lock()
		defer j.mu.Unlock()
		j.done, j.total, j.seq = done, total, j.seq+1
	})
	id := lastJob.Add(1)
	jobs.Store(id, j)
	return id
}

func lookupJob(id int64) (*job, error) {
	v, ok := jobs.Load(id)
	if !ok {
		return nil, badArg("unknown job %d", id)
	}
	return v.(*job), nil
}

// jobContext is the context of a call: that of its job, when it has one.
func jobContext(id int64) (context.Context, error) {
	if id == 0 {
		return context.Background(), nil
	}
	j, err := lookupJob(id)
	if err != nil {
		return nil, err
	}
	if err := j.ctx.Err(); err != nil {
		return nil, err
	}
	return j.ctx, nil
}

func callJob(method string, id int64) (any, error) {
	if method == "job_start" {
		return map[string]any{"job": startJob()}, nil
	}
	j, err := lookupJob(id)
	if err != nil {
		return nil, err
	}
	switch method {
	case "job_status":
		j.mu.Lock()
		defer j.mu.Unlock()
		// seq counts the reports, to tell a new one from one already seen.
		return map[string]any{"done": j.done, "total": j.total, "seq": j.seq}, nil
	case "job_cancel":
		j.cancel()
	case "job_end":
		j.cancel()
		jobs.Delete(id)
	default:
		return nil, badArg("unknown method %q", method)
	}
	return true, nil
}
