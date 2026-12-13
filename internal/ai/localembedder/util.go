package localembedder

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// extractToTemp returns the path of the bundled library, written once to a
// per-user cache. The name is kept (callers pass a pattern whose "*" is
// ignored) so existing call sites do not change.
func extractToTemp(b []byte, pattern string) (string, error) {
	name := filepath.Base(pattern)
	for i := 0; i < len(name); i++ {
		if name[i] == '*' {
			name = name[:i] + name[i+1:]
			break
		}
	}
	return extractShared(sharedCacheDir(), b, name)
}

// sharedCacheDir is where extracted libraries live: the user's cache
// directory, or the temp directory when there is none.
func sharedCacheDir() string {
	if d := os.Getenv("ZENITH_CACHE_DIR"); d != "" {
		return d
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "zenith", "lib")
	}
	return filepath.Join(os.TempDir(), "zenith-lib")
}

// extractShared writes b into dir as <sha256-prefix>-<name> unless an intact
// copy is already there, and returns its path. The file is written under a
// temporary name and renamed into place, so a reader never sees a partial
// file even when many processes start together, and a truncated leftover is
// replaced rather than trusted.
func extractShared(dir string, b []byte, name string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	final := filepath.Join(dir, hex.EncodeToString(sum[:6])+"-"+name)

	intact := func() bool {
		fi, err := os.Stat(final)
		return err == nil && fi.Size() == int64(len(b))
	}
	if intact() {
		return final, nil
	}

	f, err := os.CreateTemp(dir, ".extract-*.tmp")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	_, werr := f.Write(b)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp)
		if werr != nil {
			return "", werr
		}
		return "", cerr
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		// Another process may have won the race (and on Windows may hold the
		// file open, which makes the rename fail): an intact file is fine.
		if intact() {
			return final, nil
		}
		return "", fmt.Errorf("install %s: %w", final, err)
	}
	return final, nil
}
