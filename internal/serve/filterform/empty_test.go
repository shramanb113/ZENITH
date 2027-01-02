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

func TestNullBoundsAreAnError(t *testing.T) {
	var fe Error
	for name, cond := range map[string]map[string]any{
		"gte":          {"gte": nil},
		"lte":          {"lte": nil},
		"both":         {"gte": nil, "lte": nil},
		"gte with not": {"gte": nil, "not": 2019},
	} {
		if _, ok, err := Parse(map[string]any{"year": cond}); ok || !errors.As(err, &fe) {
			t.Errorf("%s: ok = %v, err = %v", name, ok, err)
		}
	}
	// One real bound still makes a range.
	if _, ok, err := Parse(map[string]any{"year": map[string]any{"gte": 2020, "lte": nil}}); !ok || err != nil {
		t.Errorf("one bound: ok = %v, err = %v", ok, err)
	}
}
