package collections

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// entry returns the collection called id. A shared manager also finds one that
// another process created after it started.
func (m *Manager) entry(id string) (*entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrShuttingDown
	}
	if e, ok := m.entries[id]; ok {
		return e, nil
	}
	if !m.cfg.Shared || !ValidID(id) {
		return nil, ErrNotFound
	}
	dir := filepath.Join(m.cfg.Root, id)
	meta, err := readMeta(dir)
	if err != nil {
		return nil, ErrNotFound
	}
	e := &entry{id: id, dir: dir, meta: meta}
	m.entries[id] = e
	return e, nil
}

// reload reads e's metadata again, which another process may have changed. It
// reports false when the collection is gone.
func (e *entry) reload() bool {
	meta, err := readMeta(e.dir)
	if err != nil {
		_, statErr := os.Stat(e.dir)
		return !os.IsNotExist(statErr) // unreadable for a moment: keep what is known
	}
	e.metaMu.Lock()
	e.meta = meta
	e.metaMu.Unlock()
	return true
}

// forget drops a collection another process deleted.
func (m *Manager) forget(e *entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[e.id] == e {
		delete(m.entries, e.id)
	}
}

// rescan brings the list of collections and their metadata up to date with disk.
func (m *Manager) rescan() {
	dirs, err := os.ReadDir(m.cfg.Root)
	if err != nil {
		return
	}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		if e, err := m.entry(d.Name()); err == nil {
			e.reload()
		}
	}
	m.mu.Lock()
	known := make([]*entry, 0, len(m.entries))
	for _, e := range m.entries {
		known = append(known, e)
	}
	m.mu.Unlock()
	for _, e := range known {
		if _, err := os.Stat(e.dir); os.IsNotExist(err) && e.life.TryLock() {
			if e.db == nil {
				m.forget(e)
			}
			e.life.Unlock()
		}
	}
}

// WithDir is With for a caller that keeps a file of its own beside collection
// id's index, in dir. Deleting the collection removes it too.
func (m *Manager) WithDir(ctx context.Context, id string, fn func(db *zenith.DB, dir string) error) error {
	e, err := m.acquire(id)
	if err != nil {
		return err
	}
	defer m.release(e)
	return fn(e.db, e.dir)
}
