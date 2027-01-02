package fsx

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

func TestFileOperations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	f, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write([]byte("hello world")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("W"), 6); err != nil {
		t.Fatal(err)
	}
	if off, err := f.Seek(0, io.SeekStart); off != 0 || err != nil {
		t.Fatal(off, err)
	}
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "hello World" {
		t.Fatalf("%q %v", b, err)
	}
	if err := f.Truncate(5); err != nil {
		t.Fatal(err)
	}
	if st, err := f.Stat(); err != nil || st.Size() != 5 || f.Name() != path {
		t.Fatal(st, err, f.Name())
	}
	f.Close()
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("not removed")
	}
	if Remove(path) == nil {
		t.Error("removing twice must fail")
	}
	if HeldByOther(os.ErrNotExist) {
		t.Error("a missing file is not held by another process")
	}
}

func TestRecorderReplaysTruncateRemoveAndMarks(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	rec := NewRecorder(src)
	restore := SetHooks(rec)
	defer restore()
	write := func(name, body string, then func(*File)) {
		f, err := Create(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
		then(f)
		if err := f.Sync(); err != nil {
			t.Fatal(err)
		}
	}
	write("short", "abcdef", func(f *File) { f.Truncate(3) })
	write("long", "ab", func(f *File) { f.Truncate(4) })
	write("gone", "x", func(*File) {})
	rec.Mark("written")
	if err := Remove(filepath.Join(src, "gone")); err != nil {
		t.Fatal(err)
	}
	SyncDir(src) // fails on Windows, where the hook is still told
	rec.Mark("removed")

	if got := rec.Marks(rec.Len()); !slices.Equal(got, []string{"written", "removed"}) {
		t.Errorf("marks = %v", got)
	}
	if got := rec.Marks(0); len(got) != 0 {
		t.Errorf("marks before anything = %v", got)
	}
	if err := rec.CrashState(rec.Len(), Everything, 1, dst); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"short": "abc", "long": "ab\x00\x00"} {
		if b, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v", name, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "gone")); !os.IsNotExist(err) {
		t.Error("a removal made durable survived the crash")
	}
}

func TestDiskFullStopsOnlyWrites(t *testing.T) {
	dir := t.TempDir()
	d := NewDiskFull(4)
	restore := SetHooks(d)
	defer restore()
	f, err := Create(filepath.Join(dir, "f"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n, err := f.Write([]byte("abcdef"))
	if n != 4 || !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(2); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := Rename(filepath.Join(dir, "f"), filepath.Join(dir, "g")); err != nil {
		t.Fatal(err)
	}
	SyncDir(dir)
	if err := Remove(filepath.Join(dir, "g")); err != nil {
		t.Fatal(err)
	}
	if d.Failed != 1 {
		t.Errorf("Failed = %d", d.Failed)
	}
}
