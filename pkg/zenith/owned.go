package zenith

import (
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
)

// ownedIndex answers "which stored documents have ids that say they were cut
// from this file?" without walking the index for every file. It is filled by
// one walk on first use and then told of every put; ids that have since been
// deleted stay until a lookup finds them gone. db.mu held exclusively guards it.
type ownedIndex struct {
	byFile map[string]map[string]bool // nil until first use
	scans  int                        // walks of the whole index, for tests
}

// note records a stored id.
func (o *ownedIndex) note(id string) {
	if o.byFile == nil {
		return
	}
	if ref, ok := isPart(id); ok {
		id = ref.Doc
	}
	ref, ok := chunkid.Parse(id)
	if !ok || strings.Contains(id, "||") {
		return
	}
	if o.byFile[ref.Doc] == nil {
		o.byFile[ref.Doc] = map[string]bool{}
	}
	o.byFile[ref.Doc][id] = true
}

// ownedLocked returns the recorded documents of the file. Caller holds db.mu
// exclusively.
func (db *DB) ownedLocked(file string) map[string]bool {
	if db.owned.byFile == nil {
		db.owned.byFile = map[string]map[string]bool{}
		db.owned.scans++
		for _, id := range db.engine.IDsWithPrefix("") {
			db.owned.note(id)
		}
	}
	return db.owned.byFile[file]
}
