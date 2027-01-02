//go:build !windows

package crawler_test

// Only Windows lets an open file block its owner, and only there can a test see
// that a file is open.
func isOpen(string) bool { return true }

func waitUntilOpen(string) {}
