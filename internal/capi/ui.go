package capi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/webui"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

var (
	uiMu   sync.Mutex
	uis    = map[int64]*webui.Running{}
	nextUI int64
)

// callUI is ui_start and ui_stop: the dashboard over the named collections.
func callUI(method, optsJSON string) (any, error) {
	var o struct {
		// As in collectionArgs.
		Dir             string   `json:"dir"`
		Embedder        string   `json:"embedder"`
		APIEmbedder     *apiOpts `json:"api_embedder"`
		RequireSemantic bool     `json:"require_semantic"`

		Port   int   `json:"port"`   // ui_start: 0 takes a free port
		Handle int64 `json:"handle"` // ui_stop
	}
	if err := decode(optsJSON, &o); err != nil {
		return nil, err
	}
	switch method {
	case "ui_stop":
		uiMu.Lock()
		r := uis[o.Handle]
		delete(uis, o.Handle)
		uiMu.Unlock()
		if r == nil {
			return false, nil
		}
		return true, r.Stop()
	case "ui_start":
	default:
		return nil, badArg("unknown method %q", method)
	}
	if o.Port < 0 || o.Port > 65535 {
		return nil, badArg("port %d is out of range", o.Port)
	}
	store := &sdkStore{args: collectionArgs{Collection: "check", Dir: o.Dir, Embedder: o.Embedder,
		APIEmbedder: o.APIEmbedder, RequireSemantic: o.RequireSemantic}}
	path, _, err := store.args.settings()
	if err != nil {
		return nil, err
	}
	store.dir = filepath.Dir(path)
	r, err := webui.Start(webui.Config{Store: store, Keyword: o.Embedder == "keyword"}, o.Port)
	if err != nil {
		return nil, fmt.Errorf("zenith: %w", err)
	}
	uiMu.Lock()
	defer uiMu.Unlock()
	nextUI++
	uis[nextUI] = r
	return map[string]any{"handle": nextUI, "url": r.URL}, nil
}

func stopUIs() {
	uiMu.Lock()
	running := uis
	uis = map[int64]*webui.Running{}
	uiMu.Unlock()
	for _, r := range running {
		_ = r.Stop()
	}
}

// sdkStore shows the named collections of one folder to the dashboard. It
// shares the open databases with the other collection calls.
type sdkStore struct {
	args collectionArgs
	dir  string
}

func (s *sdkStore) Names() []string {
	entries, _ := os.ReadDir(s.dir)
	var names []string
	for _, e := range entries {
		// See indexExists: a new index is only its log until it is closed.
		name, ok := strings.CutSuffix(strings.TrimSuffix(e.Name(), ".wal"), ".zdb")
		if ok && collectionName.MatchString(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func (s *sdkStore) ValidID(name string) bool { return collectionName.MatchString(name) }

func (s *sdkStore) With(_ context.Context, name string, fn func(*zenith.DB) error) error {
	return s.use(name, false, fn)
}

// use runs fn on the collection, as it is already open, or else opening it.
func (s *sdkStore) use(name string, create bool, fn func(*zenith.DB) error) error {
	a := s.args
	a.Collection = name
	path, _, err := a.settings()
	if err != nil {
		return collections.ErrInvalidID
	}
	collectionsMu.Lock()
	c := openCollections[path]
	collectionsMu.Unlock()
	if c != nil {
		c.life.RLock()
		if !c.dead && c.db != nil {
			defer c.life.RUnlock()
			return fn(c.db)
		}
		c.life.RUnlock()
	}
	c, _, _, err = a.acquire(create)
	if errors.Is(err, errNotFound) {
		return collections.ErrNotFound
	}
	if err != nil {
		return err
	}
	defer c.life.RUnlock()
	return fn(c.db)
}

func (s *sdkStore) Create(name string) (bool, error) {
	there := slices.Contains(s.Names(), name)
	err := s.use(name, true, func(*zenith.DB) error { return nil })
	return err == nil && !there, err
}

func (s *sdkStore) AddDir(ctx context.Context, name, dir string) (rep zenith.DirReport, err error) {
	err = s.use(name, true, func(db *zenith.DB) error {
		a := s.args
		a.Collection = name
		path, _, err := a.settings()
		if err != nil {
			return err
		}
		collectionsMu.Lock()
		c := openCollections[path]
		collectionsMu.Unlock()
		if c != nil {
			c.write.Lock()
			defer c.write.Unlock()
		}
		rep, err = db.AddDir(ctx, dir)
		return err
	})
	return rep, err
}

// Delete removes a collection that adding a folder made and left empty.
func (s *sdkStore) Delete(name string) error {
	a := s.args
	a.Collection = name
	path, _, err := a.settings()
	if err != nil {
		return err
	}
	collectionsMu.Lock()
	c := openCollections[path]
	collectionsMu.Unlock()
	if c != nil {
		dropEmpty(path, c)
	}
	return nil
}
