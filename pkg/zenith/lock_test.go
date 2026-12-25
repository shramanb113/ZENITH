package zenith

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// openWithLockFile opens a fresh index whose lock file already holds content.
func openWithLockFile(t *testing.T, content string) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.db")
	if err := os.WriteFile(path+".lock", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, WithBM25Only())
	if err == nil {
		err = db.Close()
	}
	return err
}

// A container killed and restarted gets the same PID again; a crash between
// creating and writing the file leaves it empty. Neither is a live holder.
func TestLeftoverLockFilesDoNotLockOut(t *testing.T) {
	for name, content := range map[string]string{
		"own pid":            fmt.Sprintf("%d\n", os.Getpid()),
		"empty":              "",
		"os lock, dead file": fmt.Sprintf("%d - flock\n", os.Getppid()),
	} {
		if err := openWithLockFile(t, content); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The kernel lock decides, whatever the file says.
func TestHeldOSLockIsRespected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := tryLockFile(f); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("999999999 - flock\n"); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(path, WithBM25Only()); !errors.Is(err, ErrLocked) {
		if err == nil {
			db.Close()
		}
		t.Fatalf("Open while locked: %v", err)
	}
	f.Close()
	db, err := Open(path, WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
}
