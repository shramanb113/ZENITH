//go:build !windows

package zenith

import (
	"errors"
	"os"
	"syscall"
)

// tryLockFile takes an exclusive kernel lock on f without waiting. Any error
// other than errLockHeld means the filesystem cannot lock.
func tryLockFile(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errLockHeld
	}
	return err
}

// removeLockFile removes the file before unlocking it, so nobody locks a file
// that is about to be unlinked without noticing (see stillAt).
func removeLockFile(f *os.File, path string) {
	os.Remove(path)
	f.Close()
}

// processAlive returns true if the process with the given PID is still running.
// On Unix, sending signal 0 probes the process without disturbing it.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	// EPERM: the process exists but belongs to another user.
	return err == nil || errors.Is(err, syscall.EPERM)
}

// processStartToken has no portable implementation on Unix (retrieving a
// process's start time without /proc or platform-specific APIs isn't
// available via the standard syscall package here); callers fall back to
// plain PID-liveness, unchanged from before this disambiguator existed.
func processStartToken(pid int) (string, bool) {
	return "", false
}
