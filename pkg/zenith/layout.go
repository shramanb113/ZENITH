package zenith

import (
	"math"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
)

// StaleLayout checks up to sample stored documents for ones an earlier version
// of ZENITH stored differently: file passages without their position in the
// file, documents longer than the model reads that were stored whole, and,
// unless the database was opened with WithoutSentenceVectors or without a
// model, documents with a passage that should have sentence vectors and has
// none (stored before them, or their embedding failed). Indexing the files or adding the documents again brings them up to date.
func (db *DB) StaleLayout(sample int) (stale, checked int) {
	if db == nil || db.closed.Load() || sample <= 0 {
		return 0, 0
	}
	db.mu.RLock()
	defer db.mu.RUnlock()
	groups := db.wantsGroups()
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
					if groups && db.lacksGroupsLocked(ref.Doc) {
						stale++
					}
				}
				continue
			}
			checked++
			if db.staleDoc(id) || groups && db.engine.LacksGroups(id) {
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

// wantsGroups reports whether what is added gets sentence vectors.
func (db *DB) wantsGroups() bool { return db.semantic && !db.opts.noSentenceVectors }

// lacksGroupsLocked reports whether any stored passage of the document id lacks
// sentence vectors it should have. Caller holds db.mu.
func (db *DB) lacksGroupsLocked(id string) bool {
	return slices.ContainsFunc(db.storedIDs(id), db.engine.LacksGroups)
}

// LacksSentenceVectors reports whether the document or file id, as added now,
// would get sentence vectors (see WithoutSentenceVectors) that what is stored
// for it does not have. Adding it again gives it them. It is false for an id
// that is not stored.
func (db *DB) LacksSentenceVectors(id string) bool {
	if db == nil || db.closed.Load() || !db.wantsGroups() {
		return false
	}
	db.mu.Lock() // ownedLocked records what it finds
	defer db.mu.Unlock()
	if db.closed.Load() {
		return false
	}
	if db.lacksGroupsLocked(id) {
		return true
	}
	for doc := range db.ownedLocked(id) {
		attrs := db.engine.GetAttrs(doc)
		if _, whole := db.engine.GetText(doc); !whole {
			attrs = db.engine.GetAttrs(chunkid.Part(doc, 0))
		}
		// A caller's own "id#..." document is not part of the file.
		if cutByAddFile(attrs, id) && db.lacksGroupsLocked(doc) {
			return true
		}
	}
	return false
}
