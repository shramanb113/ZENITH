//go:build windows

package zenith

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Windows keeps an exited process openable for as long as anything holds a
// handle to it, here the parent that has not waited for it yet.
func TestProcessAlive_ExitedButStillHeld(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "exit")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	const synchronize = 0x00100000
	h, err := syscall.OpenProcess(synchronize, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	if _, err := syscall.WaitForSingleObject(h, syscall.INFINITE); err != nil {
		t.Fatal(err)
	}
	if processAlive(cmd.Process.Pid) {
		t.Error("an exited process is reported alive, so its lock would never be taken over")
	}
}

// hold opens path so that other opens of it fail, as they do while a releasing
// holder is removing it.
func hold(t *testing.T, path string, access uint32, share uint32, del bool) windows.Handle {
	t.Helper()
	p, _ := windows.UTF16PtrFromString(path)
	h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if del {
		one := byte(1)
		if err := windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &one, 1); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func TestOpenWaitsOutLockFileBeingRemoved(t *testing.T) {
	for name, del := range map[string]bool{"delete pending": true, "opened for delete": false} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.db")
			if err := os.WriteFile(path+".lock", nil, 0o600); err != nil {
				t.Fatal(err)
			}
			h := hold(t, path+".lock", windows.DELETE, 7, del)
			time.AfterFunc(50*time.Millisecond, func() { windows.CloseHandle(h) })
			db, err := Open(path, WithBM25Only())
			if err != nil {
				t.Fatal(err)
			}
			db.Close()
		})
	}
}

func TestLockFileThatStaysUnavailableIsNotErrLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	os.WriteFile(path+".lock", nil, 0o600)
	h := hold(t, path+".lock", windows.DELETE, 7, true)
	defer windows.CloseHandle(h)
	db, err := Open(path, WithBM25Only())
	if err == nil {
		db.Close()
		t.Fatal("opened")
	}
	if errors.Is(err, ErrLocked) {
		t.Fatal(err)
	}
}
