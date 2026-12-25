//go:build !windows

package zenith

import (
	"errors"
	"os"
	"testing"
)

// kill(1, 0) from another user answers "not permitted": alive, not dead.
func TestLockOfAnotherUsersProcessIsRespected(t *testing.T) {
	if os.Getpid() == 1 {
		t.Skip("we are PID 1")
	}
	if err := openWithLockFile(t, "1\n"); !errors.Is(err, ErrLocked) {
		t.Fatalf("lock held by PID 1: %v", err)
	}
}
