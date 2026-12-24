package zenith_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func newKeywordDB(t *testing.T) *zenith.DB {
	t.Helper()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func write(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func numbered(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("func handler%d() { use(token%d) }", i+1, i+1)
		if i%3 == 2 {
			lines[i] = ""
		}
	}
	return lines
}

func TestReadRangeOfAFile(t *testing.T) {
	db := newKeywordDB(t)
	lines := numbered(400)
	p := write(t, filepath.Join(t.TempDir(), "a.go"), strings.Join(lines, "\n")+"\n")
	if _, err := db.AddFile(context.Background(), p); err != nil {
		t.Fatal(err)
	}

	span, found, err := db.ReadRange(p, zenith.ReadOptions{StartLine: 40, EndLine: 130})
	if err != nil || !found {
		t.Fatal(found, err)
	}
	if want := strings.Join(lines[39:130], "\n"); span.Text != want || span.StartLine != 40 || span.EndLine != 130 || span.Truncated {
		t.Errorf("lines %d-%d truncated=%v, text differs: %v", span.StartLine, span.EndLine, span.Truncated, span.Text != want)
	}

	span, _, _ = db.ReadRange(p, zenith.ReadOptions{StartLine: 10, MaxTokens: 100})
	if !span.Truncated || span.StartLine != 10 || span.EndLine <= 10 || len(span.Text) > 400 ||
		span.Text != strings.Join(lines[9:span.EndLine], "\n") {
		t.Errorf("budget: %d-%d truncated=%v, %d bytes", span.StartLine, span.EndLine, span.Truncated, len(span.Text))
	}

	if _, found, _ := db.ReadRange(p+".gone", zenith.ReadOptions{}); found {
		t.Error("an unknown file was found")
	}
}

func TestReadRangeOfADocumentAndOfBadUTF8(t *testing.T) {
	db := newKeywordDB(t)
	ctx := context.Background()
	if err := db.Add(ctx, "note", "one\ntwo\nthree\nfour"); err != nil {
		t.Fatal(err)
	}
	span, found, err := db.ReadRange("note", zenith.ReadOptions{StartLine: 2, EndLine: 3})
	if err != nil || !found || span.Text != "two\nthree" {
		t.Errorf("document: %q %v %v", span.Text, found, err)
	}

	// Latin-1: é is the single byte 0xE9, which is not valid UTF-8.
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, "caf\xe9 line %d marker%d end\n", i, i)
	}
	p := write(t, filepath.Join(t.TempDir(), "latin.txt"), b.String())
	if _, err := db.AddFile(ctx, p); err != nil {
		t.Fatal(err)
	}
	span, _, err = db.ReadRange(p, zenith.ReadOptions{StartLine: 250, EndLine: 250})
	if err != nil || !strings.Contains(span.Text, "line 250 marker250 end") || strings.Contains(span.Text, "\n") {
		t.Errorf("latin-1: %q %v", span.Text, err)
	}
}

func TestAddDirFollowsTheFolder(t *testing.T) {
	db := newKeywordDB(t)
	ctx := context.Background()
	dir := t.TempDir()
	a := write(t, filepath.Join(dir, "a.go"), "package a // alphaword\n")
	b := write(t, filepath.Join(dir, "sub", "b.md"), "# B\nbravoword\n")
	write(t, filepath.Join(dir, ".git", "c.txt"), "hiddenword")
	write(t, filepath.Join(dir, ".env"), "SECRET=hiddenword")
	write(t, filepath.Join(dir, "node_modules", "d.js"), "hiddenword")
	write(t, filepath.Join(dir, "e.bin"), "hiddenword")
	if err := db.Add(ctx, "mine", "a caller's own document"); err != nil {
		t.Fatal(err)
	}
	meta := zenith.FileAttrs(zenith.Attrs{"service": "auth"})

	rep, err := db.AddDir(ctx, dir, meta)
	if err != nil || rep.Added != 2 || rep.Updated != 0 || rep.Removed != 0 || len(rep.Failed) != 0 {
		t.Fatalf("first: %+v %v", rep, err)
	}
	if res, _ := db.Search(ctx, "hiddenword"); len(res) != 0 {
		t.Errorf("hidden or unsupported files were indexed: %v", res)
	}
	if res, _ := db.Search(ctx, "alphaword", zenith.WithFilter(zenith.Eq("service", "auth"))); len(res) != 1 {
		t.Errorf("metadata not attached: %v", res)
	}

	if rep, _ = db.AddDir(ctx, dir, meta); rep.Unchanged != 2 || rep.Added+rep.Updated+rep.Removed != 0 {
		t.Errorf("unchanged run: %+v", rep)
	}
	if rep, _ = db.AddDir(ctx, dir, zenith.FileAttrs(zenith.Attrs{"service": "billing"})); rep.Updated != 2 {
		t.Errorf("new metadata: %+v", rep)
	}

	write(t, a, "package a // deltaword\n")
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	rep, err = db.AddDir(ctx, dir, zenith.FileAttrs(zenith.Attrs{"service": "billing"}))
	if err != nil || rep.Updated != 1 || rep.Removed != 1 {
		t.Fatalf("change and delete: %+v %v", rep, err)
	}
	if res, _ := db.Search(ctx, "bravoword"); len(res) != 0 {
		t.Errorf("deleted file still found: %v", res)
	}
	if _, found, _ := db.Get("mine"); !found {
		t.Error("the caller's own document was removed")
	}
}

func TestAddDirLimit(t *testing.T) {
	db := newKeywordDB(t)
	dir := t.TempDir()
	for i := 0; i < 4; i++ {
		write(t, filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), "word")
	}
	rep, err := db.AddDir(context.Background(), dir, zenith.FileMaxNew(2))
	if err == nil || rep.Added != 2 || db.Count() != 2 {
		t.Errorf("limit: %+v count=%d err=%v", rep, db.Count(), err)
	}
}

// A passage cut to length is quoted exactly, and its line numbers are those of
// the quoted text.
func TestRetrieveQuotesExactlyAndCitesThoseLines(t *testing.T) {
	db := newKeywordDB(t)
	var b strings.Builder
	b.WriteString("func big() {\n")
	for i := 0; i < 60; i++ {
		if i == 40 {
			b.WriteString("\t// quokka: the needle\n")
		}
		fmt.Fprintf(&b, "\tif v%d := step(%d); v%d != nil {\n\t\treturn   v%d\n\t}\n", i, i, i, i)
	}
	b.WriteString("}\n")
	src := b.String()
	p := write(t, filepath.Join(t.TempDir(), "big.go"), src)
	if _, err := db.AddFile(context.Background(), p); err != nil {
		t.Fatal(err)
	}

	pc, err := db.Retrieve(context.Background(), "quokka needle", zenith.RetrieveOptions{PassageWords: 30})
	if err != nil || len(pc.Citations) != 1 {
		t.Fatal(len(pc.Citations), err)
	}
	quoted := strings.TrimPrefix(pc.Text, "[1] ")
	if !strings.Contains(quoted, "quokka") || !strings.Contains(src, quoted) {
		t.Fatalf("not an exact slice of the file: %q", quoted)
	}
	at := strings.Index(src, quoted)
	line := strings.Count(src[:at], "\n") + 1
	end := line + strings.Count(quoted, "\n")
	want := fmt.Sprintf("%s:%d-%d", p, line, end)
	if got := zenith.Location(pc.Citations[0].Attrs); got != want {
		t.Errorf("cited %q, quoted lines are %q", got, want)
	}
}

// Files with Windows line endings read back with plain newlines, or printing
// them on Windows doubles every line.
func TestWindowsLineEndingsComeBackPlain(t *testing.T) {
	db := newKeywordDB(t)
	p := write(t, filepath.Join(t.TempDir(), "w.go"), "func a() {\r\n\treturn quokka\r\n}\r\n")
	if _, err := db.AddFile(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	span, _, err := db.ReadRange(p, zenith.ReadOptions{})
	if err != nil || span.Text != "func a() {\n\treturn quokka\n}" {
		t.Errorf("read: %q %v", span.Text, err)
	}
	pc, err := db.Retrieve(context.Background(), "quokka", zenith.RetrieveOptions{})
	if err != nil || strings.Contains(pc.Text, "\r") || !strings.Contains(pc.Text, "{\n\treturn") {
		t.Errorf("retrieve: %q %v", pc.Text, err)
	}
}

// "source" is a name callers use for their own attribute.
func TestOwnSourceAttributeIsNotAFile(t *testing.T) {
	if got := zenith.Location(map[string]any{"source": "wiki"}); got != "" {
		t.Errorf("Location = %q, want none", got)
	}
}

func TestAddDirKeepsAFileThatYieldedNoText(t *testing.T) {
	db, ctx, dir := newKeywordDB(t), context.Background(), t.TempDir()
	p := write(t, filepath.Join(dir, "page.html"), "<html><body>quokka facts</body></html>")
	if _, err := db.AddDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	write(t, p, "<html></html>")
	rep, err := db.AddDir(ctx, dir)
	if _, found, _ := db.ReadRange(p, zenith.ReadOptions{}); err != nil || !found || rep.Removed != 0 {
		t.Errorf("found=%v report=%+v err=%v", found, rep, err)
	}
}

func TestAddDirKeepsWhatItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder whose permissions can shut the reader out")
	}
	db, ctx, dir := newKeywordDB(t), context.Background(), t.TempDir()
	p := write(t, filepath.Join(dir, "sub", "a.go"), "func quokka() {}\n")
	if _, err := db.AddDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Dir(p)
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
	rep, err := db.AddDir(ctx, dir)
	if _, found, _ := db.ReadRange(p, zenith.ReadOptions{}); err != nil || !found || rep.Removed != 0 || len(rep.Failed) != 1 {
		t.Errorf("found=%v report=%+v err=%v", found, rep, err)
	}
}

func TestAddDirCountsAnEmptiedFileAsRemoved(t *testing.T) {
	db, ctx, dir := newKeywordDB(t), context.Background(), t.TempDir()
	p := write(t, filepath.Join(dir, "a.txt"), "quokka\n")
	if _, err := db.AddDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	write(t, p, "")
	rep, err := db.AddDir(ctx, dir)
	if err != nil || rep.Removed != 1 || db.Count() != 0 {
		t.Errorf("report=%+v count=%d err=%v", rep, db.Count(), err)
	}
}

func TestReadRangeDoesNotMixFilesNamedAlike(t *testing.T) {
	db, ctx, dir := newKeywordDB(t), context.Background(), t.TempDir()
	a := write(t, filepath.Join(dir, "a.txt"), "first file\n")
	write(t, filepath.Join(dir, "a.txt#b.md"), "second file\n")
	if _, err := db.AddDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	span, _, err := db.ReadRange(a, zenith.ReadOptions{})
	if err != nil || span.Text != "first file" {
		t.Errorf("read %q %v", span.Text, err)
	}
}
