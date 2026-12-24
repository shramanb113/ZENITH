//go:build !windows

package crawler

// Elsewhere an open handle does not keep others from reading.
func isBusy(error) bool { return false }
