package collections

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestReadSideOfACollection(t *testing.T) {
	m, _ := newTestManager(t, nil)
	ctx := context.Background()
	if _, _, err := m.Create("c", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Upsert(ctx, "c", map[string]string{"d": "the refund window is thirty days"}, map[string]zenith.Attrs{"d": {"lang": "en"}}); err != nil {
		t.Fatal(err)
	}
	if a, err := m.GetDocAttrs(ctx, "c", "d"); err != nil || a["lang"] != "en" {
		t.Errorf("attrs = %v, %v", a, err)
	}
	if _, err := m.GetDocAttrs(ctx, "c", "x"); !errors.Is(err, ErrDocNotFound) {
		t.Errorf("missing doc: %v", err)
	}
	if sem, err := m.Semantic(ctx, "c"); err != nil || sem {
		t.Errorf("semantic = %v, %v with no model", sem, err)
	}
	pc, err := m.Retrieve(ctx, "c", "refund window", zenith.RetrieveOptions{})
	if err != nil || !strings.Contains(pc.Text, "thirty days") {
		t.Errorf("retrieve = %q, %v", pc.Text, err)
	}
	var seen string
	err = m.WithDir(ctx, "c", func(_ *zenith.DB, dir string) error {
		seen = dir
		return os.WriteFile(filepath.Join(dir, "beside"), nil, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Delete("c"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(seen, "beside")); !os.IsNotExist(err) {
		t.Error("a file kept beside the index survived the delete")
	}
	for name, err := range map[string]error{
		"attrs":    func() error { _, err := m.GetDocAttrs(ctx, "c", "d"); return err }(),
		"semantic": func() error { _, err := m.Semantic(ctx, "c"); return err }(),
		"retrieve": func() error { _, err := m.Retrieve(ctx, "c", "q", zenith.RetrieveOptions{}); return err }(),
		"with dir": m.WithDir(ctx, "c", func(*zenith.DB, string) error { return nil }),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s on a deleted collection: %v", name, err)
		}
	}
}

// A shared manager sees what another process puts in its root and takes out.
// A second manager on the same root is refused within one process, so the other
// process is played by moving a collection in and removing it.
func TestSharedManagerSeesChangesOnDisk(t *testing.T) {
	other, otherRoot := newTestManager(t, nil)
	if _, _, err := other.Create("moved-in", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := other.CloseAll(); err != nil {
		t.Fatal(err)
	}
	m, root := newTestManager(t, func(c *Config) { c.Shared = true })
	if l := m.List(); len(l) != 0 {
		t.Fatalf("list = %+v", l)
	}
	dir := filepath.Join(root, "moved-in")
	if err := os.Rename(filepath.Join(otherRoot, "moved-in"), dir); err != nil {
		t.Fatal(err)
	}
	if info, err := m.Stat("moved-in"); err != nil || info.ID != "moved-in" {
		t.Fatalf("stat: %+v %v", info, err)
	}
	if l := m.List(); len(l) != 1 {
		t.Errorf("list = %+v", l)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if l := m.List(); len(l) != 0 {
		t.Errorf("a deleted collection is still listed: %+v", l)
	}
	if _, err := m.Stat("never"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}
