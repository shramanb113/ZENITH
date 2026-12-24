package collections

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Another process finds a collection by its metadata, so none may be there
// before this one holds the index, and a folder whose index another holds is
// never removed.
func TestCreatePublishesOnlyAnIndexItHolds(t *testing.T) {
	root := t.TempDir()
	m, err := New(Config{Root: root, Shared: true})
	if err != nil {
		t.Fatal(err)
	}
	defer m.CloseAll()
	real := openIndex
	defer func() { openIndex = real }()

	openIndex = func(path string, opts ...zenith.Option) (*zenith.DB, error) {
		if _, err := readMeta(filepath.Dir(path)); err == nil {
			t.Error("the collection was visible before its index was open")
		}
		return real(path, opts...)
	}
	if _, _, err := m.Create("a", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Upsert(context.Background(), "a", map[string]string{"d": "text"}, nil); err != nil {
		t.Fatal(err)
	}

	openIndex = func(string, ...zenith.Option) (*zenith.DB, error) { return nil, zenith.ErrLocked }
	if _, _, err := m.Create("b", CreateOptions{}); !errors.Is(err, zenith.ErrLocked) {
		t.Fatalf("Create = %v, want ErrLocked", err)
	}
	if _, err := os.Stat(filepath.Join(root, "b")); err != nil {
		t.Errorf("the folder of a locked index was removed: %v", err)
	}
}
