package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestOpenErrorForALockedIndex(t *testing.T) {
	err := openError("x.db", fmt.Errorf("open index x.db: %w", zenith.ErrLocked))
	if !errors.Is(err, zenith.ErrLocked) {
		t.Error("ErrLocked is lost")
	}
	msg := err.Error()
	if strings.Count(msg, "x.db") != 1 || !strings.Contains(msg, "--db") || !strings.Contains(msg, "wait") {
		t.Errorf("message: %s", msg)
	}
}
