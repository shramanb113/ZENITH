package zenith

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsInvalidInput(t *testing.T) {
	for _, e := range []error{ErrInvalidID, ErrIDTooLong, ErrEmptyDocument, ErrInvalidAttrs, ErrInvalidOption, ErrInvalidFilter} {
		if !IsInvalidInput(fmt.Errorf("wrapped: %w", e)) {
			t.Errorf("%v should be invalid input", e)
		}
	}
	for _, e := range []error{nil, ErrClosed, ErrLocked, errors.New("disk on fire")} {
		if IsInvalidInput(e) {
			t.Errorf("%v should not be invalid input", e)
		}
	}
}
