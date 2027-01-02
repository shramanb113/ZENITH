package crawler_test

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// isOpen reports whether someone has path open: opening it sharing nothing
// then fails.
func isOpen(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return errors.Is(err, windows.ERROR_SHARING_VIOLATION)
	}
	_ = windows.CloseHandle(h)
	return false
}

// waitUntilOpen returns when someone opens path, or after a second.
func waitUntilOpen(path string) {
	for end := time.Now().Add(time.Second); !isOpen(path) && time.Now().Before(end); {
	}
}
