package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// buildOllamaIndex makes a one-document index with the given Ollama model, then
// puts the flags back to what a command given none of them sees.
func buildOllamaIndex(t *testing.T, url, model string) {
	t.Helper()
	cliFlags.embedder, cliFlags.ollamaURL, cliFlags.ollamaModel = "ollama", url, model
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(context.Background(), "a", "alpha"); err != nil {
		t.Fatal(err)
	}
	teardown()
	cliFlags.embedder, cliFlags.ollamaModel = "auto", "nomic-embed-text"
}

func TestCommandsWithoutFlagsFollowAnOllamaIndex(t *testing.T) {
	url := cliOllama(t)
	for _, model := range []string{"nomic-embed-text", "mxbai-embed-large", "all-minilm:l6-v2"} {
		dir := withTestCLIFlags(t)
		t.Setenv("USERPROFILE", dir)
		cliFlags.dbPath = filepath.Join(dir, "o.db")
		buildOllamaIndex(t, url, model)

		db, _, teardown, err := buildDB()
		if err != nil {
			t.Fatalf("%s: %v", model, err)
		}
		if n := db.Count(); n != 1 {
			t.Errorf("%s: %d documents", model, n)
		}
		teardown()
		if cliFlags.embedder != "ollama" || cliFlags.ollamaModel != model {
			t.Errorf("%s: followed as %q %q", model, cliFlags.embedder, cliFlags.ollamaModel)
		}
	}
}

// Following an API index would send text to a third party unasked.
func TestCommandsWithoutFlagsDoNotFollowAnAPIIndex(t *testing.T) {
	url, _ := cliAPI(t, nil)
	useAPI(t, url)
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(context.Background(), "a", "alpha"); err != nil {
		t.Fatal(err)
	}
	teardown()
	cliFlags.embedder, cliFlags.embedURL, cliFlags.embedModel = "auto", "", ""
	followOllamaIndex(cliFlags.dbPath)
	if cliFlags.embedder != "auto" || cliFlags.embedModel != "" {
		t.Errorf("an API index was followed: %q %q", cliFlags.embedder, cliFlags.embedModel)
	}
}

func TestDoctorReportsAnUnreachableOllama(t *testing.T) {
	url := cliOllama(t)
	dir := withTestCLIFlags(t)
	t.Setenv("USERPROFILE", dir)
	cliFlags.dbPath = filepath.Join(dir, "o.db")
	buildOllamaIndex(t, url, "nomic-embed-text")

	if c := embedderCheck(cliFlags.dbPath, url); !c.ok {
		t.Errorf("reachable: %+v", c)
	}
	c := embedderCheck(cliFlags.dbPath, "http://127.0.0.1:1")
	if c.ok || !strings.Contains(c.msg, "cannot reach") {
		t.Errorf("unreachable: %+v", c)
	}
}
