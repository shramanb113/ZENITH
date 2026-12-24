package crawler

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// TrueCase returns abs spelled as the folders on disk spell it, where file
// names ignore case (Windows, macOS): ids are made from paths, and two
// spellings of one folder would index it twice. Parts that cannot be looked up
// are left as given.
func TrueCase(abs string) string {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		return abs
	}
	abs = filepath.Clean(abs)
	parent := filepath.Dir(abs)
	if parent == abs { // a volume root
		if v := filepath.VolumeName(abs); len(v) == 2 {
			return strings.ToUpper(v) + abs[2:]
		}
		return abs
	}
	parent = TrueCase(parent)
	name := filepath.Base(abs)
	entries, err := os.ReadDir(parent)
	if err == nil {
		match := ""
		for _, e := range entries {
			if e.Name() == name {
				match = name
				break
			}
			if match == "" && strings.EqualFold(e.Name(), name) {
				match = e.Name()
			}
		}
		if match != "" {
			name = match
		}
	}
	return filepath.Join(parent, name)
}
