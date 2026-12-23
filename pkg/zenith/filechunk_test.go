package zenith

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/store/fsx"
)

func writeFile(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// rebuild concatenates the passages of the file stored as id, in order.
func rebuild(t *testing.T, db *DB, id string, n int) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(mustGet(t, db, id+"#c"+itoa(i)))
	}
	return b.String()
}

func TestAddFile_RebuildsFile(t *testing.T) {
	ctx := context.Background()
	for _, src := range []string{"../../README.md", "zenith.go"} {
		raw, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		db := openTokens(t, ":memory:")
		id := filepath.Base(src)
		n, err := db.AddFile(ctx, src, FileID(id))
		if err != nil {
			t.Fatal(err)
		}
		if got := rebuild(t, db, id, n); got != sanitiseText(string(raw)) {
			t.Fatalf("%s: %d passages give %d bytes back, file has %d", src, n, len(got), len(raw))
		}
		db.Close()
	}
}

func TestAddFile_EveryPassageFits(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	path := writeFile(t, filepath.Join(t.TempDir(), "a.md"), "# Title\n\n"+longText("w", 500))
	if _, err := db.AddFile(ctx, path, FileID("a.md")); err != nil {
		t.Fatal(err)
	}
	emb := db.counter.(*tokenEmbedder)
	for _, in := range emb.inputs {
		if n := emb.CountTokens(in); n > emb.budget {
			t.Fatalf("embedded %d tokens, budget %d: %q", n, emb.budget, in)
		}
	}
	for _, id := range stored(db) {
		if strings.Contains(id, "||") {
			t.Fatalf("a passage was split again: %s", id)
		}
	}
}

func TestAddFile_EmbedsPathAndHeading(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	path := writeFile(t, filepath.Join(t.TempDir(), "guide.md"), "# Tokens\n\n"+longText("w", 60))
	n, err := db.AddFile(ctx, path, FileID("docs/guide.md"))
	if err != nil || n < 2 {
		t.Fatalf("AddFile = %d, %v", n, err)
	}
	found := false
	for _, in := range db.counter.(*tokenEmbedder).inputs {
		found = found || strings.HasPrefix(in, "docs/guide.md\nTokens\n")
	}
	if !found {
		t.Fatalf("no input carries the path and heading: %q", db.counter.(*tokenEmbedder).inputs)
	}
	text := mustGet(t, db, "docs/guide.md#c1")
	if strings.HasPrefix(text, "docs/guide.md") {
		t.Fatalf("stored text has a prefix: %q", text)
	}
	a, err := db.GetAttrs("docs/guide.md#c1")
	if err != nil || a["_heading"] != "Tokens" || a["_line"].(float64) <= 1 || a["_chunk"] != float64(1) {
		t.Fatalf("attrs %v, %v", a, err)
	}
	rs, err := db.Search(ctx, "w59")
	if err != nil || len(rs) == 0 || len(rs[0].Chunks) != 1 || rs[0].Chunks[0].Line == 0 || rs[0].Chunks[0].Heading != "Tokens" {
		t.Fatalf("search: %+v %v", rs, err)
	}
}

func TestAddFile_DoesNotRemoveCallerHashIDs(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	for _, id := range []string{"guide#draft", "guide#c99"} {
		if err := db.Add(ctx, id, "my own note"); err != nil {
			t.Fatal(err)
		}
	}
	path := writeFile(t, filepath.Join(t.TempDir(), "guide.md"), longText("w", 100))
	for range 2 {
		if _, err := db.AddFile(ctx, path, FileID("guide")); err != nil {
			t.Fatal(err)
		}
	}
	mustGet(t, db, "guide#draft")
	mustGet(t, db, "guide#c99")
}

func TestAddFile_SourceOverride(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	path := writeFile(t, filepath.Join(t.TempDir(), "upload-123.txt"), "hello there")
	if _, err := db.AddFile(ctx, path, FileID("report.txt"), FileSource("report.txt")); err != nil {
		t.Fatal(err)
	}
	a, err := db.GetAttrs("report.txt#c0")
	if err != nil || a["source"] != "report.txt" {
		t.Fatalf("attrs %v, %v", a, err)
	}
}

func TestAddFile_ReplaceIsAtomic(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	files := t.TempDir()
	rec := fsx.NewRecorder(root)
	restore := fsx.SetHooks(rec)
	defer restore()

	db := openTokens(t, filepath.Join(root, plName))
	versions := []string{longText("a", 100), longText("b", 200), "short\n", longText("c", 70)}
	for _, v := range versions {
		path := writeFile(t, filepath.Join(files, "f.txt"), v)
		if _, err := db.AddFile(ctx, path, FileID("f")); err != nil {
			t.Fatal(err)
		}
		rec.Mark("ack")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	restore()

	ops := rec.Ops()
	for k := 0; k <= len(ops); k++ {
		acked := 0
		for _, m := range rec.Marks(k) {
			if m == "ack" {
				acked++
			}
		}
		for _, mode := range []fsx.Persistence{fsx.Nothing, fsx.Everything, fsx.Torn} {
			dst := filepath.Join(t.TempDir(), "crash")
			if err := rec.CrashState(k, mode, int64(k)*13+5, dst); err != nil {
				t.Fatal(err)
			}
			db := openTokens(t, filepath.Join(dst, plName))
			n := len(db.IDs("f#"))
			got := rebuild(t, db, "f", n)
			db.Close()
			ok := n == 0 && acked == 0
			for i := max(acked-1, 0); n > 0 && i <= acked && i < len(versions); i++ {
				ok = ok || got == versions[i]
			}
			if !ok {
				t.Fatalf("cut after op %d/%d, mode %v, %d acked: %d passages matching neither version", k, len(ops), mode, acked, n)
			}
		}
	}
}

func TestAddFile_Image(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	path := writeFile(t, filepath.Join(t.TempDir(), "network-diagram.png"), "not really a png")
	n, err := db.AddFile(ctx, path, FileID("pic"))
	if err != nil || n != 1 {
		t.Fatalf("AddFile = %d, %v", n, err)
	}
	if !slices.Contains(stored(db), "pic") || !strings.Contains(mustGet(t, db, "pic"), "network") {
		t.Fatalf("stored %v", stored(db))
	}
}

func TestAddFile_EmptiedFileKeepsSiblingHashFile(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	dir := t.TempDir()
	path := writeFile(t, filepath.Join(dir, "a.md"), longText("a", 100))
	sibling := writeFile(t, filepath.Join(dir, "a.md#x"), longText("x", 40))
	for id, p := range map[string]string{"a.md": path, "a.md#x": sibling} {
		if _, err := db.AddFile(ctx, p, FileID(id)); err != nil {
			t.Fatal(err)
		}
	}
	// Callers' own documents that only look like passages of a.md.
	if err := db.Add(ctx, "a.md#draft", "my own note"); err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(ctx, "a.md#c99", "my own note", Attrs{"source": "web"}); err != nil {
		t.Fatal(err)
	}
	siblings := len(db.IDs("a.md#x#"))

	writeFile(t, path, "")
	if _, err := db.AddFile(ctx, path, FileID("a.md")); !errors.Is(err, crawler.ErrNotIndexable) {
		t.Fatalf("AddFile of an emptied file = %v, want ErrNotIndexable", err)
	}
	want := []string{"a.md#c99", "a.md#draft"}
	for i := range siblings {
		want = append(want, "a.md#x#c"+itoa(i))
	}
	slices.Sort(want)
	if got := db.IDs(""); siblings == 0 || !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
}

func TestAddFile_ImageFallbackUsesSourceName(t *testing.T) {
	ctx := context.Background()
	db := openTokens(t, ":memory:")
	defer db.Close()
	dir := filepath.Join(t.TempDir(), "tempdir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := writeFile(t, filepath.Join(dir, "upload-123.png"), "not really a png")

	if _, err := db.AddFile(ctx, path, FileID("named"), FileSource("network-diagram.png")); err != nil {
		t.Fatal(err)
	}
	if got := mustGet(t, db, "named"); got != "network diagram png" {
		t.Fatalf("with FileSource: indexed %q", got)
	}
	if _, err := db.AddFile(ctx, path, FileID("unnamed")); err != nil {
		t.Fatal(err)
	}
	if got := mustGet(t, db, "unnamed"); got != "upload 123 png" {
		t.Fatalf("without FileSource: indexed %q", got)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }
