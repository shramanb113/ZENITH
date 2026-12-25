package crawler_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// `zenith watch run ./docs` passes the root as typed. Ids stay absolute, and a
// folder moved out and back is indexed again.
func TestWatcher_Live_RelativeRoot(t *testing.T) {
	for _, rel := range []string{".", "./root"} {
		t.Run(rel, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "root")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			if rel == "." {
				t.Chdir(root)
			} else {
				t.Chdir(base)
			}
			idx := newLiveIndexer()
			startWatching(t, idx, filepath.FromSlash(rel))

			away, in := filepath.Join(base, "away"), filepath.Join(root, "in")
			a := filepath.Join(in, "sub", "a.txt")
			mkFile(t, filepath.Join(away, "sub", "a.txt"), "alpha")
			for range 2 {
				if err := renameFolder(away, in); err != nil {
					t.Fatal(err)
				}
				waitIDs(t, idx, a)
				if err := renameFolder(in, away); err != nil {
					t.Fatal(err)
				}
				waitIDs(t, idx)
			}
		})
	}
}

// With the root ".", folders that appear later are already under its subtree
// watch: a watch of their own would hold a handle below the folders above them.
func TestWatcher_Live_DotRootFoldersStayRenamable(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	idx := newLiveIndexer()
	startWatching(t, idx, ".")

	first := filepath.Join(root, "x", "first.txt")
	mkFile(t, first, "first")
	waitIDs(t, idx, first)
	second := filepath.Join(root, "x", "y", "second.txt")
	mkFile(t, second, "second")
	waitIDs(t, idx, first, second)
	time.Sleep(200 * time.Millisecond) // for the Create event of y to be handled

	if err := renameFolder(filepath.Join(root, "x"), filepath.Join(root, "z")); err != nil {
		t.Fatalf("renaming a folder beneath the watched root: %v", err)
	}
	waitIDs(t, idx, filepath.Join(root, "z", "first.txt"), filepath.Join(root, "z", "y", "second.txt"))
}

// recordingSweeper notes which folders it was asked to sweep.
type recordingSweeper struct {
	*liveIndexer
	swept []string
}

func (r *recordingSweeper) Sweep(_ context.Context, dir string) ([]string, error) {
	r.swept = append(r.swept, dir)
	return nil, nil
}

func TestWatcher_Overflow_SweepsAbsoluteRoots(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	idx := &recordingSweeper{liveIndexer: newLiveIndexer()}
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // register the root and return
	if err := w.Watch(ctx, "."); err != nil {
		t.Fatal(err)
	}
	w.SimulateError(context.Background(), fsnotify.ErrEventOverflow)

	want, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(idx.swept, []string{want}) {
		t.Fatalf("swept %q, want %q", idx.swept, want)
	}
}
