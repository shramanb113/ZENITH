package collections

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Another process may be reading collection.json while it is replaced; Windows
// refuses a plain rename then.
func TestMetaRenameWhileRead(t *testing.T) {
	dir := t.TempDir()
	if err := writeMeta(dir, Meta{}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(dir, metaFileName))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { f.Close() })
	if err := writeMeta(dir, Meta{}); err != nil {
		t.Error(err)
	}
	time.Sleep(80 * time.Millisecond)
}
