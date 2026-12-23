package crawler

import (
	"path/filepath"
	_ "unsafe" // for go:linkname

	"github.com/fsnotify/fsnotify"
)

// Windows refuses to rename or move a folder while any handle is open beneath
// it, so one watch per subfolder (what the other platforms use) would stop the
// user from renaming folders for as long as the watcher runs. Instead each root
// gets a single subtree watch, which holds one handle, on the root itself.
//
// fsnotify implements subtree watches (a path ending in `\...`) but still keeps
// them behind this unexported switch. TestWatcher_Live_RenamedDirectory fails
// if an fsnotify upgrade changes that.
//
//go:linkname fsnotifyEnableRecurse github.com/fsnotify/fsnotify.enableRecurse
var fsnotifyEnableRecurse bool

func init() { fsnotifyEnableRecurse = true }

// One buffer now receives the events of a whole tree, so ask for a large one.
const treeBufferSize = 1 << 20

// watchTree watches root and everything beneath it.
func (w *Watcher) watchTree(root string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.watching[root]; ok {
		return nil
	}
	pattern := filepath.Join(root, "...")
	if err := w.watcher.AddWith(pattern, fsnotify.WithBufferSize(treeBufferSize)); err != nil {
		// Network shares refuse buffers above 64 KB, the default.
		if err := w.watcher.Add(pattern); err != nil {
			return err
		}
	}
	w.watching[root] = struct{}{}
	return nil
}

// watchCreatedDir has nothing to do: the root's subtree watch covers it.
func (w *Watcher) watchCreatedDir(string) error { return nil }
