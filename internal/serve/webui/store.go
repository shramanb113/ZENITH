package webui

import (
	"context"
	"errors"
	"log/slog"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Store is the collections the dashboard shows.
type Store interface {
	Names() []string
	ValidID(name string) bool
	// With runs fn on an open collection. An unknown name is
	// collections.ErrNotFound.
	With(ctx context.Context, name string, fn func(db *zenith.DB) error) error
	// Create makes an empty collection; created is false when it was there.
	Create(name string) (created bool, err error)
	AddDir(ctx context.Context, name, dir string) (zenith.DirReport, error)
	Delete(name string) error
}

// managerStore is the collections folder of `zenith serve --http` and the MCP
// server.
type managerStore struct{ *collections.Manager }

func (m managerStore) Names() []string {
	var names []string
	for _, info := range m.List() {
		names = append(names, info.ID)
	}
	return names
}

func (m managerStore) ValidID(name string) bool { return collections.ValidID(name) }

func (m managerStore) Create(name string) (bool, error) {
	_, _, err := m.Manager.Create(name, collections.CreateOptions{})
	if errors.Is(err, collections.ErrExists) {
		return false, nil
	}
	return err == nil, err
}

func (m managerStore) AddDir(ctx context.Context, name, dir string) (zenith.DirReport, error) {
	return m.AddDirSearchableFirst(ctx, name, dir)
}

func (c Config) logger() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}
