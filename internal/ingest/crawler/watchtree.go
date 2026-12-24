package crawler

// Which directories are watched.
//
// On Windows one subtree watch per root is used when available (see package
// winrecurse): it holds no handle below the root, so folders can be renamed.
// Everywhere else, and when that fails, each directory gets its own watch.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/fsnotify/fsnotify"
)

// One buffer receives the events of a whole tree, so ask for a large one.
const treeBufferSize = 1 << 20

// within reports whether path is root or lies beneath it.
func within(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

// watchTree watches root and everything beneath it.
func (w *Watcher) watchTree(root string) error {
	root = filepath.Clean(root)
	if w.underSubtree(root) {
		return nil
	}
	if runtime.GOOS == "windows" {
		if w.addSubtree(root) {
			return nil
		}
		w.warnOnce.Do(func() {
			slog.Warn("crawler: no subtree watches; folders with subfolders cannot be renamed while they are watched")
		})
	}
	if err := w.addDir(root); err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if path != root && Skipped(d.Name(), true) {
			return filepath.SkipDir
		}
		awaitUnlocked(context.Background(), path) // WalkDir reads it next
		return w.addDir(path)
	})
}

// addSubtree tries to watch root's whole tree with one watch.
func (w *Watcher) addSubtree(root string) bool {
	pattern := filepath.Join(root, "...")
	if err := w.watcher.AddWith(pattern, fsnotify.WithBufferSize(treeBufferSize)); err != nil {
		// Network shares refuse buffers above 64 KB, the default.
		if err := w.watcher.Add(pattern); err != nil {
			return false
		}
	}
	// Without the switch fsnotify takes the pattern for an ordinary path, and
	// Add can succeed while watching nothing of use. Only a subtree watch is
	// listed under the root itself.
	if !slices.Contains(w.watcher.WatchList(), root) {
		_ = w.watcher.Remove(pattern)
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.watching[root] = struct{}{}
	w.subtrees[root] = struct{}{}
	return true
}

func (w *Watcher) underSubtree(path string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for root := range w.subtrees {
		if within(path, root) {
			return true
		}
	}
	return false
}

// covered reports whether changes made in dir are being reported.
func (w *Watcher) covered(dir string) bool {
	if w.underSubtree(dir) {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.watching[dir]
	return ok
}

func (w *Watcher) addDir(dir string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.watching[dir]; ok {
		return nil
	}
	if err := w.watcher.Add(dir); err != nil {
		return err
	}
	w.watching[dir] = struct{}{}
	return nil
}

// forgetDirs drops the watches on a removed or renamed directory and on those
// beneath it. A watch left behind would keep reporting under the old name, and
// would stop a new directory of that name from being watched.
//
// Remove waits for fsnotify's reader, which in turn waits for its events to be
// taken, so this is safe only because Watch drains them on a separate goroutine
// (see pump).
func (w *Watcher) forgetDirs(path string) {
	path = filepath.Clean(path)
	var drop []string
	w.mu.Lock()
	for dir := range w.watching {
		if within(dir, path) {
			drop = append(drop, dir)
			delete(w.watching, dir)
			delete(w.subtrees, dir)
		}
	}
	w.mu.Unlock()
	for _, dir := range drop {
		_ = w.watcher.Remove(dir) // fails when fsnotify already dropped it
	}
}
