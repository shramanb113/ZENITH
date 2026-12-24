package collections

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A process killed while creating a collection leaves a folder with an index and
// no metadata. Creating it again finishes it.
func TestCreateFinishesAnInterruptedCreation(t *testing.T) {
	for _, shared := range []bool{false, true} {
		root := t.TempDir()
		m, err := New(Config{Root: root, Shared: shared, LockWait: 50_000_000})
		if err != nil {
			t.Fatal(err)
		}
		defer m.CloseAll()
		db, err := openIndex(filepath.Join(mkdir(t, root, "a"), "index.db"), m.openOpts("a")...)
		if err != nil {
			t.Fatal(err)
		}

		// While its creator holds the index, the folder is left alone.
		if _, _, err := m.Create("a", CreateOptions{}); !errors.Is(err, ErrExists) {
			t.Fatalf("shared=%v: Create of a locked folder = %v, want ErrExists", shared, err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}

		if _, _, err := m.Create("a", CreateOptions{}); err != nil {
			t.Fatalf("shared=%v: %v", shared, err)
		}
		if _, err := m.Upsert(context.Background(), "a", map[string]string{"d": "text"}, nil); err != nil {
			t.Fatalf("shared=%v: %v", shared, err)
		}
		if _, _, err := m.Create("a", CreateOptions{}); !errors.Is(err, ErrExists) {
			t.Fatalf("shared=%v: second Create = %v, want ErrExists", shared, err)
		}
	}
}

func mkdir(t *testing.T, root, name string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}
