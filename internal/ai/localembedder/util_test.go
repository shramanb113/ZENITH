package localembedder

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// The bundled runtime library is written to disk once and reused by every
// process afterwards. Writing a fresh copy per start leaked tens of megabytes
// into the temp directory every time an agent launched the server.
func TestExtractShared_ReusesOneCopyAcrossCalls(t *testing.T) {
	dir := t.TempDir()
	blob := []byte("pretend this is a shared library")

	a, err := extractShared(dir, blob, "ort.dll")
	if err != nil {
		t.Fatal(err)
	}
	b, err := extractShared(dir, blob, "ort.dll")
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatalf("second call wrote a new copy: %q vs %q", a, b)
	}
	if got, _ := os.ReadFile(a); string(got) != string(blob) {
		t.Fatalf("content = %q", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("%d files in the cache, want 1", len(entries))
	}
}

func TestExtractShared_DifferentContentGetsItsOwnFile(t *testing.T) {
	dir := t.TempDir()
	a, _ := extractShared(dir, []byte("v1"), "ort.dll")
	b, _ := extractShared(dir, []byte("v2"), "ort.dll")
	if a == b {
		t.Fatal("an upgraded library must not reuse the old file")
	}
}

// A damaged or truncated cached file (killed mid-write, disk trouble) is
// replaced, not trusted.
func TestExtractShared_RepairsATruncatedFile(t *testing.T) {
	dir := t.TempDir()
	blob := []byte("complete contents")
	p, _ := extractShared(dir, blob, "ort.dll")
	if err := os.WriteFile(p, blob[:3], 0o644); err != nil {
		t.Fatal(err)
	}
	p2, err := extractShared(dir, blob, "ort.dll")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p2); string(got) != string(blob) {
		t.Fatalf("not repaired: %q", got)
	}
}

// Many processes start at once; none may see a half-written file.
func TestExtractShared_ConcurrentStartersAllGetACompleteFile(t *testing.T) {
	dir := t.TempDir()
	blob := make([]byte, 1<<20)
	for i := range blob {
		blob[i] = byte(i)
	}
	var wg sync.WaitGroup
	paths := make([]string, 16)
	for i := range paths {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p, err := extractShared(dir, blob, "ort.bin")
			if err != nil {
				t.Error(err)
				return
			}
			paths[i] = p
		}(i)
	}
	wg.Wait()
	for _, p := range paths {
		if fi, err := os.Stat(p); err != nil || fi.Size() != int64(len(blob)) {
			t.Fatalf("%q: %v", p, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) != 0 {
		t.Fatalf("temp files left behind: %v", left)
	}
}
