package sharedfile_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/sharedfile"
)

func TestOpenAndReadFile(t *testing.T) {
	// Longer than the old 260 character limit of Windows paths.
	dir := filepath.Join(t.TempDir(), strings.Repeat("a", 150), strings.Repeat("b", 150))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := sharedfile.ReadFile(path); err != nil || string(got) != "hello" {
		t.Fatalf("ReadFile = %q, %v", got, err)
	}
	f, size, err := sharedfile.OpenSized(path)
	if err != nil || size != 5 {
		t.Fatalf("OpenSized = %d, %v", size, err)
	}
	defer f.Close()
	if err := os.Remove(path); err != nil {
		t.Fatalf("deleting an open file: %v", err)
	}
	var pathErr *os.PathError
	if _, err := sharedfile.Open(path); !errors.Is(err, os.ErrNotExist) || !errors.As(err, &pathErr) {
		t.Fatalf("opening a missing file: %v", err)
	}
}
