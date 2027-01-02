package filterform

import (
	"errors"
	"testing"
)

func TestEmptyObjectConditionIsAnError(t *testing.T) {
	var fe Error
	if _, ok, err := Parse(map[string]any{"year": map[string]any{}}); ok || !errors.As(err, &fe) {
		t.Errorf("ok = %v, err = %v", ok, err)
	}
}
