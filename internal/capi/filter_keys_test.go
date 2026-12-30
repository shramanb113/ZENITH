package capi

import (
	"strings"
	"testing"
)

// The Node and Python libraries send their filter through Search here.
func TestSearchRejectsAnUnknownFilterKey(t *testing.T) {
	h, err := Open(":memory:", `{"bm25_only":true}`)
	if err != nil {
		t.Fatal(err)
	}
	defer Close(h)
	_, err = Search(h, "text", `{"filter":{"op":"range","field":"price","lte":100}}`)
	if err == nil || !strings.Contains(err.Error(), `unknown key "lte"`) {
		t.Fatalf("err = %v, want one naming the unknown key", err)
	}
	if code := codeOf(err); code != "invalid_argument" {
		t.Errorf("code %q, want invalid_argument", code)
	}
}
