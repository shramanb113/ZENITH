package zenith

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// heldEmbedder stops in the middle of embedding any text that mentions "hold".
type heldEmbedder struct{ entered, release chan struct{} }

func (e heldEmbedder) Dimensions() int { return 4 }

func (e heldEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	if strings.Contains(text, "hold") {
		e.entered <- struct{}{}
		<-e.release
	}
	return []float32{1, 0, 0, 0}, nil
}

func (e heldEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i], _ = e.Embed(ctx, t)
	}
	return out, nil
}

func TestAdd_ReadsRunWhileEmbedding(t *testing.T) {
	ctx := context.Background()
	e := heldEmbedder{entered: make(chan struct{}, 1), release: make(chan struct{})}
	db, err := Open(":memory:", WithEmbedder(e))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	added := make(chan error, 1)
	go func() { added <- db.Add(ctx, "slow", "please hold") }()
	<-e.entered
	read := make(chan struct{})
	go func() {
		db.Count()
		close(read)
	}()
	select {
	case <-read:
	case <-time.After(2 * time.Second):
		t.Error("Count waited for another document's embedding")
	}
	close(e.release)
	if err := <-added; err != nil {
		t.Fatal(err)
	}
	<-read
	if n := db.Count(); n != 1 {
		t.Errorf("Count = %d, want 1", n)
	}
}

func TestAdd_IDEndingInPipeStaysOneDocument(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	if err := db.Add(ctx, "row|", longText("w", 600)); err != nil {
		t.Fatal(err)
	}
	if db.Passages("row|") < 2 {
		t.Fatalf("the document was not cut: %d passages", db.Passages("row|"))
	}
	if n := db.Count(); n != 1 {
		t.Errorf("Count = %d, want 1", n)
	}
	if ids := db.IDs(""); len(ids) != 1 || ids[0] != "row|" {
		t.Errorf("IDs = %q, want [row|]", ids)
	}
}

func TestAddFile_RefusesIDsThatReadAsAnotherFilesPage(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	path := writeFile(t, filepath.Join(t.TempDir(), "a.txt"), "hello there")
	for _, id := range []string{"ticket#p2", "scan#ocr", "scan#ocr3"} {
		if _, err := db.AddFile(ctx, path, FileID(id)); !errors.Is(err, ErrInvalidID) {
			t.Errorf("AddFile(FileID(%q)) = %v, want ErrInvalidID", id, err)
		}
	}
	for _, id := range []string{"C#", "notes#p", "a#p2.txt"} {
		if _, err := db.AddFile(ctx, path, FileID(id)); err != nil {
			t.Errorf("AddFile(FileID(%q)) = %v, want nil", id, err)
		}
	}
}

func TestAddFile_KeepsCallerDocumentsWithASource(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	path := writeFile(t, filepath.Join(t.TempDir(), "guide.md"), "hello there")
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(ctx, "guide#c7", "my own note", Attrs{"source": "wiki"}); err != nil {
		t.Fatal(err)
	}
	// What AddFile stored before passages carried positions.
	if err := db.AddWithAttrs(ctx, "guide#c50", "an old passage", Attrs{"source": abs}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddFile(ctx, path, FileID("guide")); err != nil {
		t.Fatal(err)
	}
	mustGet(t, db, "guide#c7")
	if n := db.Passages("guide#c50"); n != 0 {
		t.Error("the earlier version's passage is still there")
	}
}

// Indexing a directory must not walk the whole index once for every file.
func TestAddFile_ScansTheIndexOnce(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	dir := t.TempDir()
	for i, name := range []string{"a.txt", "b.txt", "c.txt"} {
		path := writeFile(t, filepath.Join(dir, name), longText("w", 300*(i+1)))
		if _, err := db.AddFile(ctx, path, FileID(name)); err != nil {
			t.Fatal(err)
		}
	}
	// A shorter version still loses its old passages.
	before := db.Count()
	path := writeFile(t, filepath.Join(dir, "c.txt"), "short now")
	if _, err := db.AddFile(ctx, path, FileID("c.txt")); err != nil {
		t.Fatal(err)
	}
	if n := db.Passages("c.txt#c1"); n != 0 {
		t.Errorf("an earlier passage is still there (%d documents before)", before)
	}
	if db.owned.scans != 1 {
		t.Errorf("the index was scanned %d times for 4 files, want 1", db.owned.scans)
	}
}
