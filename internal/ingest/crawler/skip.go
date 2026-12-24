package crawler

import (
	"os"
	"path/filepath"
	"strings"
)

// dependencyDirs hold other people's code and build output.
var dependencyDirs = map[string]bool{"node_modules": true, "vendor": true, "__pycache__": true, "venv": true}

// Skipped reports whether an entry called name is left out when a folder is
// indexed: hidden files and folders, which often hold credentials, and
// dependency folders. It does not apply to the folder that was asked for.
func Skipped(name string, isDir bool) bool {
	return strings.HasPrefix(name, ".") || isDir && dependencyDirs[name]
}

// skippedBelow reports whether path is left out of the watched folder it is in.
func (w *Watcher) skippedBelow(path string) bool {
	w.mu.Lock()
	root := ""
	for _, r := range w.roots {
		if within(path, r) && len(r) > len(root) {
			root = r
		}
	}
	w.mu.Unlock()
	if root == "" || path == root {
		return false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for i, p := range parts {
		isDir := i < len(parts)-1 || isDirectory(path)
		if Skipped(p, isDir) {
			return true
		}
	}
	return false
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
