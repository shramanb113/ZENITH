package main

import "testing"

func TestVersionLine(t *testing.T) {
	if got, want := versionLine(), "zenith-mcp "+serverVersion; got != want {
		t.Errorf("versionLine() = %q, want %q", got, want)
	}
}
