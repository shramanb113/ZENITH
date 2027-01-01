package ranking

import "sync"

// RowScores adds up scores for the documents of one block of consecutive row
// numbers (a segment), in an array instead of a map: a document hit by many
// posting lists costs an index, not a hash, per hit. Contributions add up in
// call order, so the totals are bit-identical to `m[id] += x` into a map.
type RowScores struct {
	slot []int32 // row -> 1+position in rows and sums; 0 = not seen
	rows []int32
	sums []float64
}

var rowScoresPool = sync.Pool{New: func() any { return new(RowScores) }}

// NewRowScores returns an empty accumulator for rows [0, n). Release it when done.
func NewRowScores(n int) *RowScores {
	a := rowScoresPool.Get().(*RowScores)
	if cap(a.slot) < n {
		a.slot = make([]int32, n)
	}
	a.slot = a.slot[:n]
	return a
}

// Add adds x to row's total.
func (a *RowScores) Add(row int, x float64) {
	if s := a.slot[row]; s != 0 {
		a.sums[s-1] += x
		return
	}
	a.rows = append(a.rows, int32(row))
	a.sums = append(a.sums, 0+x) // as adding to a missing map entry
	a.slot[row] = int32(len(a.rows))
}

// Len is how many rows were added to.
func (a *RowScores) Len() int { return len(a.rows) }

// Each calls fn once per row added to, in first-touch order.
func (a *RowScores) Each(fn func(row int, sum float64)) {
	for i, row := range a.rows {
		fn(int(row), a.sums[i])
	}
}

// Release empties a and returns it to the pool; a must not be used afterwards.
func (a *RowScores) Release() {
	for _, row := range a.rows {
		a.slot[:cap(a.slot)][row] = 0
	}
	a.rows, a.sums = a.rows[:0], a.sums[:0]
	rowScoresPool.Put(a)
}
