package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// The demo runs, and its premise holds: no document contains the query's words.
func TestDemoRuns(t *testing.T) {
	// The demo needs the embedding model, which a build without CGo lacks.
	db, err := zenith.Open(":memory:", zenith.WithRequireSemantic())
	if err != nil {
		t.Skip(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	defer func() { os.Stdout = old }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	main()
	w.Close()
	out := <-done

	if corpusContains(queryWords) {
		t.Error("a document contains a query word, so the demo shows nothing")
	}
	for _, want := range []string{"heart attack symptoms", "None of the", "BM25", "ZENITH hybrid"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
}

func TestTextHelpers(t *testing.T) {
	lines := wrap("one two three four", 9)
	if strings.Join(lines, "|") != "one two|three|four" {
		t.Errorf("wrap = %q", lines)
	}
	if wrap("", 5) != nil || truncate("abc", 5) != "abc" || truncate("abcdef", 3) != "abc…" {
		t.Error("wrap or truncate")
	}
	if !containsAny("a heart", queryWords) || containsAny("liver", queryWords) {
		t.Error("containsAny")
	}
}
