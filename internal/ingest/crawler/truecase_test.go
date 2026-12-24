package crawler_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// Where names ignore case, a folder typed in another case is the same folder
// and its files must get the same ids.
func TestFolderTypedInAnotherCaseGivesTheSameIDs(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("names are case-sensitive here")
	}
	dir := filepath.Join(t.TempDir(), "MyNotes")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTempFileAt(t, dir, "a.txt", "hello")
	idx := &recordingIndexer{}
	w, _ := crawler.NewWatcher(idx)
	defer w.Close()
	if err := w.IndexDir(context.Background(), strings.ToLower(dir)); err != nil {
		t.Fatal(err)
	}
	if len(idx.added) != 1 || !strings.HasSuffix(idx.added[0], filepath.Join("MyNotes", "a.txt")) {
		t.Errorf("ids = %v, want the folder's own spelling", idx.added)
	}
}
