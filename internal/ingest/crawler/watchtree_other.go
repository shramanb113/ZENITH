//go:build !windows

package crawler

import (
	"os"
	"path/filepath"
)

// watchTree watches root and every directory beneath it.
func (w *Watcher) watchTree(root string) error {
	if err := w.addDir(root); err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		return w.addDir(path)
	})
}

// watchCreatedDir watches a directory that appeared beneath a watched root.
func (w *Watcher) watchCreatedDir(dir string) error { return w.watchTree(dir) }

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
