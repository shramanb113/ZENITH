package zenithui

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestStart_Failures(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	port := taken.Addr().(*net.TCPAddr).Port
	if _, err := Start(Options{CollectionsDir: t.TempDir(), Port: port}); err == nil {
		t.Error("started on a port in use")
	}
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, nil, 0o600)
	if _, err := Start(Options{CollectionsDir: file}); err == nil {
		t.Error("started over a file")
	}
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if _, err := Start(Options{}); err == nil {
		t.Error("started without a home folder")
	}
}

func TestStart_DefaultFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s, err := Start(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Stat(filepath.Join(home, ".zenith", "collections")); err != nil {
		t.Error(err)
	}
}

func TestDatabases(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "a.md"), []byte("zebra crossing"), 0o600)
	d, ctx := databases{"b": db, "a": db}, context.Background()
	if n := d.Names(); len(n) != 2 || n[0] != "a" || !d.ValidID("a") || d.ValidID("") {
		t.Error(n)
	}
	nothing := func(*zenith.DB) error { return nil }
	if err := d.With(ctx, "c", nothing); !errors.Is(err, collections.ErrNotFound) {
		t.Error(err)
	}
	if made, err := d.Create("a"); made || err != nil {
		t.Error(made, err)
	}
	if _, err := d.Create("c"); !errors.Is(err, collections.ErrNotFound) {
		t.Error("made one:", err)
	}
	if _, err := d.AddDir(ctx, "c", src); !errors.Is(err, collections.ErrNotFound) {
		t.Error(err)
	}
	if rep, err := d.AddDir(ctx, "a", src); err != nil || rep.Added != 1 {
		t.Error(rep, err)
	}
	if err := d.Delete("a"); err != nil || db.Count() != 1 {
		t.Error("Delete touched the database", err)
	}
}
