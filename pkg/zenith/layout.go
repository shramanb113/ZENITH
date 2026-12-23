package zenith

import (
	"math"
	"strings"
)

// StaleLayout checks up to sample stored documents for ones an earlier version
// of ZENITH stored differently: file passages without their position in the
// file, and documents longer than the model reads that were stored whole.
// Indexing the files or adding the documents again brings them up to date.
func (db *DB) StaleLayout(sample int) (stale, checked int) {
	if db == nil || db.closed.Load() || sample <= 0 {
		return 0, 0
	}
	db.mu.RLock()
	defer db.mu.RUnlock()
	// Parts after the first are not documents of their own, so ask for more
	// ids until the sample is full or there are no more.
	for n := sample; ; n = min(n, math.MaxInt/2) * 2 {
		ids := db.engine.IDsWithPrefixN("", n)
		stale, checked = 0, 0
		for _, id := range ids {
			if checked == sample {
				break
			}
			if ref, ok := isPart(id); ok {
				if ref.Index == 0 {
					checked++
				}
				continue
			}
			checked++
			if db.staleDoc(id) {
				stale++
			}
		}
		if checked == sample || len(ids) < n {
			return stale, checked
		}
	}
}

// staleDoc reports whether the stored id, which is not a part, is in an older
// layout. Caller holds db.mu.
func (db *DB) staleDoc(id string) bool {
	if strings.Contains(id, "||") {
		return true // the chunk ids used before "#"
	}
	attrs := db.engine.GetAttrs(id)
	if _, ok := fileChunk(id, attrs); ok {
		_, positioned := attrs["_start"]
		_, unpositioned := attrs["_source"] // OCR and filename text has no position
		return !positioned && !unpositioned
	}
	if db.counter == nil {
		return false
	}
	text, ok := db.engine.GetText(id)
	return ok && db.counter.CountTokens(text) > db.counter.TokenBudget()
}
