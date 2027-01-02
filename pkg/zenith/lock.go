package zenith

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shramanb113/ZENITH/internal/store/fsx"
)

// inProcReg prevents two Open calls in the same process from targeting the
// same database file. Keyed by absolute path.
var inProcReg sync.Map // map[string]struct{}

type fileLock struct {
	absPath  string
	lockPath string
	file     *os.File // holds the operating-system lock while open
}

// osLockMark ends the lock file of a holder that also holds an operating-system
// lock on it. The kernel drops that lock when the process exits, so whoever can
// take it knows the holder is gone without looking at PIDs.
const osLockMark = "flock"

var errLockHeld = errors.New("lock held")

// acquireLock grabs both the in-process registry slot and a cross-process
// lock on absPath+".lock". Returns ErrLocked immediately if either is
// already held. On success the caller must call release() when done.
//
// The PID written into the file still serves older binaries, and filesystems
// that cannot lock.
func acquireLock(absPath string) (*fileLock, error) {
	// In-process check first — fast path.
	if _, loaded := inProcReg.LoadOrStore(absPath, struct{}{}); loaded {
		return nil, ErrLocked
	}
	l, err := lockFile(absPath)
	if err != nil {
		inProcReg.Delete(absPath)
		return nil, err
	}
	return l, nil
}

func lockFile(absPath string) (*fileLock, error) {
	lockPath := absPath + ".lock"
	wait := time.Millisecond
	for tries := 0; tries < 5; tries++ { // a releasing holder can remove the file under our feet
		created := true
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if os.IsExist(err) {
			created = false
			f, err = os.OpenFile(lockPath, os.O_RDWR, 0o600)
			if os.IsNotExist(err) {
				continue
			}
		}
		if fsx.HeldByOther(err) && wait < time.Second {
			time.Sleep(wait)
			wait *= 2
			tries--
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("zenith: lock file: %w", err)
		}
		lockErr := tryLockFile(f)
		if errors.Is(lockErr, errLockHeld) {
			f.Close()
			return nil, ErrLocked
		}
		if !stillAt(f, lockPath) {
			f.Close()
			continue
		}
		data, err := io.ReadAll(f)
		if err != nil {
			f.Close()
			return nil, ErrLocked
		}
		if !abandoned(string(data), lockErr == nil, created) {
			f.Close()
			return nil, ErrLocked
		}
		token := lockToken(lockErr == nil)
		if err := f.Truncate(0); err != nil {
			f.Close()
			return nil, fmt.Errorf("zenith: lock file: %w", err)
		}
		if _, err := f.WriteAt([]byte(token), 0); err != nil {
			f.Close()
			return nil, fmt.Errorf("zenith: lock file: %w", err)
		}
		return &fileLock{absPath: absPath, lockPath: lockPath, file: f}, nil
	}
	return nil, ErrLocked
}

// stillAt reports whether f is still the file named path.
func stillAt(f *os.File, path string) bool {
	a, errA := f.Stat()
	b, errB := os.Stat(path)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

// abandoned reports whether an existing lock file may be taken over. locked
// says that we hold the operating-system lock on it.
func abandoned(content string, locked, created bool) bool {
	fields := strings.Fields(content)
	switch {
	case len(fields) == 0:
		// Without the OS lock, an empty file someone else made may be one a
		// holder is about to write.
		return locked || created
	case locked && len(fields) == 3 && fields[2] == osLockMark:
		return true
	}
	return isStale(fields)
}

// lockToken formats this process's lock-file contents: PID, plus a
// process-start disambiguator when the platform can supply one (see
// processStartToken). The token lets isStale tell a live process that
// genuinely holds the lock apart from an unrelated process that merely
// inherited the same, recycled PID after the original holder died.
func lockToken(locked bool) string {
	pid := os.Getpid()
	tok, ok := processStartToken(pid)
	switch {
	case locked && ok:
		return fmt.Sprintf("%d %s %s\n", pid, tok, osLockMark)
	case locked:
		return fmt.Sprintf("%d - %s\n", pid, osLockMark)
	case ok:
		return fmt.Sprintf("%d %s\n", pid, tok)
	}
	return fmt.Sprintf("%d\n", pid)
}

// release removes the lock file and frees the in-process registry slot.
func (l *fileLock) release() {
	removeLockFile(l.file, l.lockPath)
	inProcReg.Delete(l.absPath)
}

// isStale decides from the PID (and, if present, the process-start token) in a
// lock file whether its holder is gone. It is the only test for files written
// by older binaries, which hold no operating-system lock.
//
// Our own PID is stale: this process holds no such lock (the in-process
// registry says so), so an earlier life did, as PID 1 does after a container
// restart. When a stored token is present and the PID is alive, a different
// current token means the OS recycled the PID.
func isStale(fields []string) bool {
	pid, err := strconv.Atoi(fields[0])
	if err != nil {
		return false
	}
	if pid == os.Getpid() || !processAlive(pid) {
		return true
	}
	if len(fields) < 2 || fields[1] == "-" {
		return false
	}
	currentToken, ok := processStartToken(pid)
	if !ok {
		// Can't read the current token to compare — don't guess stale.
		return false
	}
	return currentToken != fields[1]
}
