// Package legacyimport carries documents over from the retired Pebble
// document journal into a zenith.DB.
//
// Older servers kept every document added since their last save in a Pebble
// journal (./data/pebble). The library now owns durability through its own
// write-ahead log, so on first start the server drains the old journal into
// the DB once and sets it aside. Pebble stays in use only for the embedding
// cache.
package legacyimport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/store/storage"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Target is the part of a DB the import writes to.
type Target interface {
	AddWithAttrs(ctx context.Context, id, text string, attrs zenith.Attrs) error
	Delete(ctx context.Context, id string) error
}

// Result says what an import did.
type Result struct {
	Imported int // documents written
	Deleted  int // deletions applied
	Skipped  int // entries the DB refused (e.g. empty text); logged by the caller via Err
	Retired  string
}

// ImportJournal drains the journal in dir into dst and, once every entry is
// applied, renames dir to dir+".imported" so it is never applied twice. A
// missing dir is not an error: there is nothing to import.
func ImportJournal(ctx context.Context, dir string, dst Target) (Result, error) {
	var res Result
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return res, nil
	} else if err != nil {
		return res, err
	}
	eng, err := storage.Open(storage.EngineConfig{Dir: dir})
	if err != nil {
		return res, fmt.Errorf("legacyimport: open journal: %w", err)
	}
	replayErr := eng.Replay(func(key, value []byte, isDelete bool) error {
		id, chunkAttrs := storableID(string(key))
		if isDelete {
			if err := dst.Delete(ctx, id); err != nil {
				if zenith.IsInvalidInput(err) {
					skip(&res, id, err)
					return nil
				}
				return fmt.Errorf("delete %q: %w", id, err)
			}
			res.Deleted++
			return nil
		}
		text, _, attrs := index.DecodeJournalValue(value)
		// An old entry may use a name that is reserved now; it was never a
		// position, so it goes rather than stopping the server from starting.
		for _, name := range chunkid.PositionAttrs {
			delete(attrs, name)
		}
		merged := zenith.Attrs(index.AttrsToAny(attrs))
		if len(chunkAttrs) > 0 {
			if merged == nil {
				merged = zenith.Attrs{}
			}
			for k, v := range chunkAttrs {
				merged[k] = v
			}
		}
		if err := dst.AddWithAttrs(ctx, id, text, merged); err != nil {
			// Refused for what it is: it would be refused again on every start.
			// The retired journal still holds it.
			if zenith.IsInvalidInput(err) {
				skip(&res, id, err)
				return nil
			}
			return fmt.Errorf("import %q: %w", id, err)
		}
		res.Imported++
		return nil
	})
	closeErr := eng.Close()
	if replayErr != nil {
		return res, fmt.Errorf("legacyimport: %w", replayErr)
	}
	if closeErr != nil {
		return res, fmt.Errorf("legacyimport: close journal: %w", closeErr)
	}
	retired := dir + ".imported"
	if _, err := os.Stat(retired); err == nil {
		retired = fmt.Sprintf("%s.%d", retired, time.Now().Unix())
	}
	// The store has just closed; on Windows its files can stay locked for a
	// moment, so retry the rename before reporting a failure.
	var rerr error
	for attempt := 0; attempt < 50; attempt++ {
		if rerr = os.Rename(dir, retired); rerr == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rerr != nil {
		return res, fmt.Errorf("legacyimport: retire journal: %w", rerr)
	}
	res.Retired = retired
	return res, nil
}

func skip(res *Result, id string, err error) {
	res.Skipped++
	if len(id) > 120 {
		id = id[:120] + "..."
	}
	slog.Warn("legacyimport: skipped an entry the library refuses", "id", id, "error", err)
}

var (
	legacyText  = regexp.MustCompile(`^(.+)\|\|p(\d+)\|\|c(\d+)\|\|text\|\|(.*)$`)
	legacyImage = regexp.MustCompile(`^(.+)\|\|p(\d+)\|\|img(\d+)\|\|ocr$`)
	legacyOCR   = regexp.MustCompile(`^(.+)\|\|ocr\|\|c(\d+)$`) // a standalone image
)

// storableID maps an id that uses the reserved "||" separator (the old PDF
// and image chunk ids) to a legal one, returning the chunk's position as attributes.
func storableID(id string) (string, map[string]any) {
	if !strings.Contains(id, "||") {
		return id, nil
	}
	if m := legacyText.FindStringSubmatch(id); m != nil {
		page, _ := strconv.Atoi(m[2])
		chunk, _ := strconv.Atoi(m[3])
		return fmt.Sprintf("%s#p%d#c%d", m[1], page, chunk),
			map[string]any{"_page": page, "_chunk": chunk, "_bbox": m[4]}
	}
	if m := legacyImage.FindStringSubmatch(id); m != nil {
		page, _ := strconv.Atoi(m[2])
		img, _ := strconv.Atoi(m[3])
		return fmt.Sprintf("%s#p%d#img%d", m[1], page, img),
			map[string]any{"_page": page, "_image": img, "_source": "ocr"}
	}
	if m := legacyOCR.FindStringSubmatch(id); m != nil {
		chunk, _ := strconv.Atoi(m[2])
		return fmt.Sprintf("%s#ocr#c%d", m[1], chunk),
			map[string]any{"_chunk": chunk, "_source": "ocr"}
	}
	return strings.ReplaceAll(id, "||", "#"), nil
}
