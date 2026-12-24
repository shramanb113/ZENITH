package zenith

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/segment"
	"github.com/shramanb113/ZENITH/internal/store/storage/wal"
)

// checkOrphanSegments reports an index whose manifest is missing although
// segments lie beside path. Opening that as a new index would overwrite them.
//
// An index first written by v0.2.0 is in this state after a crash in its first
// checkpoint, and loses nothing: the log still holds every document. So the
// segments are ignored if log mentions all their documents. A segment that does
// not verify was never finished, provided there is a log at all.
func checkOrphanSegments(path string, log []wal.Record) error {
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		return nil
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var logged map[string]bool
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), base+".seg-") {
			continue
		}
		if logged == nil {
			logged = map[string]bool{}
			for _, rec := range log {
				members, err := rec.Expand()
				if err != nil {
					continue
				}
				for _, m := range members {
					logged[string(m.Key)] = true
				}
			}
		}
		if !logCovers(filepath.Join(dir, e.Name()), logged) {
			return fmt.Errorf("the manifest %s is missing but %s holds documents the log does not", base, e.Name())
		}
	}
	return nil
}

func logCovers(segPath string, logged map[string]bool) bool {
	s, err := segment.Open(segPath)
	if err != nil {
		return len(logged) > 0
	}
	defer s.Close()
	if s.Verify() != nil {
		return len(logged) > 0
	}
	for i := range s.NumDocs() {
		if !logged[s.Orig(i)] {
			return false
		}
	}
	return true
}

// moveIndexAside moves the files of the index at path (not its write-ahead log)
// into a new folder beside it, so that nothing later overwrites or deletes them.
func moveIndexAside(path string) (string, error) {
	dir, base := filepath.Dir(path), filepath.Base(path)
	aside, err := os.MkdirTemp(dir, base+".corrupt-*")
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	// The manifest goes last: until it has moved, a failure part way through
	// still leaves an index that reports itself damaged.
	var names []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, base+".seg-") || n == base+".ann" || n == base+".tmp" {
			names = append(names, n)
		}
	}
	for _, n := range append(names, base) {
		if err := os.Rename(filepath.Join(dir, n), filepath.Join(aside, n)); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	return aside, nil
}
