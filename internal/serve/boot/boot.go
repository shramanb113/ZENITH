// Package boot opens the index the way every server binary should: through
// the library, then draining whatever an older server left behind.
package boot

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/shramanb113/ZENITH/internal/store/legacyimport"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// LiveCheckpoint is how often a long-running writer (serve, watch) saves its
// index so that a read-only reader in another process, such as `zenith search`
// run while it is up, sees what was indexed no more than this long ago. A
// checkpoint with nothing new to save costs nothing.
const LiveCheckpoint = 10 * time.Second

// Paths are the on-disk locations the server uses.
type Paths struct {
	DB            string // the index (zenith.db, with its .wal and segments beside it)
	LegacyJournal string // the retired Pebble document journal, drained on start
	EmbedCache    string // persistent embedding cache
	PDFRoot       string // the only directory IndexPDF may read from
}

func DefaultPaths() Paths {
	return Paths{
		DB:            "zenith.db",
		LegacyJournal: "./data/pebble",
		EmbedCache:    "./data/embcache",
		PDFRoot:       "./data/pdfs",
	}
}

// OpenDB opens the index through the library, so durability and crash
// recovery are the library's write-ahead log, then carries over anything an
// older server left in its Pebble journal.
func OpenDB(ctx context.Context, p Paths, opts ...zenith.Option) (*zenith.DB, legacyimport.Result, error) {
	db, err := zenith.Open(p.DB, opts...)
	if err != nil {
		return nil, legacyimport.Result{}, fmt.Errorf("open index %s: %w", p.DB, err)
	}
	res, err := legacyimport.ImportJournal(ctx, p.LegacyJournal, db)
	if err != nil {
		_ = db.Close()
		return nil, res, fmt.Errorf("import legacy journal: %w", err)
	}
	if res.Imported > 0 || res.Deleted > 0 {
		slog.Info("Imported documents from the legacy journal",
			"imported", res.Imported, "deleted", res.Deleted, "skipped", res.Skipped, "kept_at", res.Retired)
	}
	return db, res, nil
}
