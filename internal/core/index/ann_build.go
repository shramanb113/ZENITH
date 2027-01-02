package index

import (
	"maps"
	"slices"
	"sync/atomic"

	"github.com/shramanb113/ZENITH/internal/core/ann"

	"github.com/shramanb113/ZENITH/internal/panics"
)

// A graph that an add makes necessary (the corpus crossed the threshold, or
// the graph holds too many deleted nodes) is built without the engine lock.
// Until it is ready, searches use the old graph, or the exact scan if there
// is none.

const (
	// annCatchUp is how many changed documents are few enough to apply under
	// the write lock, and annRounds bounds how long a busy writer can make the
	// build chase it.
	annCatchUp = 32
	annRounds  = 5
)

type annBuild struct {
	touched   map[uint64]struct{} // changed since the vectors were copied; guarded by Engine.mu
	cancelled atomic.Bool
}

// annTouchLocked notes a change the graph being built has not seen.
func (e *Engine) annTouchLocked(id uint64) {
	if e.annBuild != nil {
		e.annBuild.touched[id] = struct{}{}
	}
}

func (e *Engine) cancelANNBuildLocked() {
	if e.annBuild != nil {
		e.annBuild.cancelled.Store(true)
		e.annBuild = nil
	}
}

func (e *Engine) startANNBuildLocked() {
	if e.annBuild != nil {
		return
	}
	b := &annBuild{touched: map[uint64]struct{}{}}
	e.annBuild = b
	// Copies: a flush or compaction may unmap the originals meanwhile.
	items := e.annItemsLocked()
	for i := range items {
		items[i].v = slices.Clone(items[i].v)
	}
	e.annWG.Add(1)
	go e.buildANN(b, items)
}

// WaitANN waits for a graph being built in the background, if any.
func (e *Engine) WaitANN() { e.annWG.Wait() }

func (e *Engine) buildANN(b *annBuild, items []annItem) {
	defer e.annWG.Done()
	// finishANN releases its locks with defers, so they are free here.
	defer panics.Recover("index: building the ANN graph", func(err error) {
		e.mu.Lock()
		if e.annBuild == b {
			e.annBuild = nil
		}
		e.mu.Unlock()
		e.fail(err)
	})
	failpoint("ann-build")
	g := ann.New(annM, annEFConstruction)
	apply := func(changes []annItem) {
		for _, c := range changes {
			if b.cancelled.Load() {
				return
			}
			if c.v == nil {
				g.Delete(c.id)
				continue
			}
			g.Insert(c.id, Float16ToFloats(c.v), c.v)
		}
	}
	apply(items)

	for round := 1; ; round++ {
		changes, done := e.finishANN(b, g, round, apply)
		if done {
			return
		}
		apply(changes)
	}
}

// finishANN installs the graph if little has changed since the last round.
// Otherwise it returns copies of what did, to be applied without the lock.
func (e *Engine) finishANN(b *annBuild, g *ann.Index, round int, apply func([]annItem)) ([]annItem, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.annBuild != b {
		return nil, true
	}
	e.vectors.Lock()
	defer e.vectors.Unlock()

	var changes []annItem
	for _, id := range slices.Sorted(maps.Keys(b.touched)) {
		changes = append(changes, annItem{id, slices.Clone(e.vecOf(id))})
	}
	if len(changes) > annCatchUp && round < annRounds {
		b.touched = map[uint64]struct{}{}
		return changes, false
	}
	apply(changes)
	e.annBuild = nil
	// Point the nodes at the vectors where they live now, not at the copies.
	if err := g.Rebind(e.vecOf); err != nil {
		e.rebuildANNLocked() // a change went unrecorded
		return nil, true
	}
	e.installANNLocked(g)
	e.annChanges = 1
	e.maybeSaveANNAsyncLocked(true) // so the next open does not rebuild again
	return nil, true
}
