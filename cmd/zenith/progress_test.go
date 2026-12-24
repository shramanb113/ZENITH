package main

import "testing"

// Piped output has no live counter, so it gets a line now and then.
func TestPlainProgress(t *testing.T) {
	var lines int
	for n := int64(1); n <= 250; n++ {
		if plainProgress(n) != "" {
			lines++
		}
	}
	if lines != 2 {
		t.Errorf("%d lines for 250 files, want 2", lines)
	}
}
