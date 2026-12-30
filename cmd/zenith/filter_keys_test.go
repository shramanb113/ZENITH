package main

import (
	"strings"
	"testing"
)

func TestBuildFilterRejectsAnUnknownKey(t *testing.T) {
	_, _, err := buildFilter(nil, `{"op":"range","field":"price","lte":100}`)
	if err == nil || !strings.Contains(err.Error(), `unknown key "lte"`) {
		t.Fatalf("err = %v, want one naming the unknown key", err)
	}
}
