package zenith

import (
	"os"
	"path/filepath"
	"strings"
)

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
