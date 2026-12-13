package main

import (
	"strings"
	"testing"
)

func TestSnippet_ShowsTheMatchingStretchOnOneShortLine(t *testing.T) {
	text := "Intro paragraph about nothing in particular.\n\nLater on, PostgreSQL offers point-in-time recovery for bad deploys.\n\nOutro."
	got := snippet(text, "recovery deploys", 12, 90)
	if strings.ContainsAny(got, "\r\n\t") {
		t.Errorf("a snippet is one line, got %q", got)
	}
	if !strings.Contains(got, "recovery") {
		t.Errorf("the snippet should be the part that matched, got %q", got)
	}
	if len([]rune(got)) > 90 {
		t.Errorf("snippet too long (%d runes): %q", len([]rune(got)), got)
	}
	if snippet("   \n ", "x", 10, 90) != "" {
		t.Error("blank text has no snippet")
	}
}
