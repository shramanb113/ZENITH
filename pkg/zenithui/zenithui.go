// Package zenithui starts the local dashboard of `zenith ui` from a Go program:
// one page that searches collections and adds folders to them. It listens on
// 127.0.0.1 only, lets in only who holds the link it returns, and the page
// loads nothing from the internet.
//
// It is a package of its own so that importing pkg/zenith does not bring the
// web framework in.
package zenithui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/webui"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Options say what the dashboard shows. The zero value shows the collections of
// ~/.zenith/collections, as `zenith ui` does, on a free port.
type Options struct {
	// Databases shows these open databases, by name, instead of a collections
	// folder. The dashboard can search them and add folders to them; it makes
	// and closes none.
	Databases map[string]*zenith.DB
	// CollectionsDir is the folder of collections, when Databases is nil.
	CollectionsDir string
	// Embedder is the model of the collections in CollectionsDir; nil searches
	// by keywords only.
	Embedder zenith.Embedder
	// Port to listen on; 0 takes a free one.
	Port int
}

// Server is a running dashboard.
type Server struct {
	// URL is the page to open in a browser on this machine. It ends in
	// ?token= and a secret made for this run, without which every request is
	// refused: do not log it. A program sends it as "Authorization: Bearer".
	URL     string
	running *webui.Running
	manager *collections.Manager
	stop    context.CancelFunc
}

// Start serves the dashboard in the background until Close.
func Start(o Options) (*Server, error) {
	s := &Server{}
	cfg := webui.Config{}
	if o.Databases != nil {
		cfg.Store = databases(o.Databases)
		cfg.Keyword = true
		for _, db := range o.Databases {
			cfg.Keyword = cfg.Keyword && !db.Semantic()
		}
	} else {
		dir := o.CollectionsDir
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("zenithui: %w", err)
			}
			dir = filepath.Join(home, ".zenith", "collections")
		}
		mgr, err := collections.New(collections.Config{Root: dir, Embedder: o.Embedder, Shared: true, IdleClose: time.Second})
		if err != nil {
			return nil, fmt.Errorf("zenithui: %w", err)
		}
		ctx, stop := context.WithCancel(context.Background())
		go mgr.Run(ctx, 250*time.Millisecond)
		s.manager, s.stop = mgr, stop
		cfg.Manager, cfg.Keyword = mgr, o.Embedder == nil
	}
	running, err := webui.Start(cfg, o.Port)
	if err != nil {
		_ = s.closeManager()
		return nil, fmt.Errorf("zenithui: %w", err)
	}
	s.running, s.URL = running, running.URL
	return s, nil
}

// Close stops the dashboard. The databases given to Start stay open.
func (s *Server) Close() error {
	return errors.Join(s.running.Stop(), s.closeManager())
}

func (s *Server) closeManager() error {
	if s.manager == nil {
		return nil
	}
	s.stop()
	return s.manager.CloseAll()
}

// databases is a fixed set of open databases.
type databases map[string]*zenith.DB

func (d databases) Names() []string {
	names := make([]string, 0, len(d))
	for name := range d {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (d databases) ValidID(name string) bool { return name != "" }

func (d databases) With(_ context.Context, name string, fn func(*zenith.DB) error) error {
	db, ok := d[name]
	if !ok {
		return collections.ErrNotFound
	}
	return fn(db)
}

func (d databases) Create(name string) (bool, error) {
	if _, ok := d[name]; !ok {
		return false, collections.ErrNotFound
	}
	return false, nil
}

func (d databases) AddDir(ctx context.Context, name, dir string) (zenith.DirReport, error) {
	db, ok := d[name]
	if !ok {
		return zenith.DirReport{}, collections.ErrNotFound
	}
	return db.AddDir(ctx, dir)
}

func (d databases) Delete(string) error { return nil }
