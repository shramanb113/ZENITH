//go:build windows

package zenith

import (
	"os/exec"
	"syscall"
	"testing"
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
