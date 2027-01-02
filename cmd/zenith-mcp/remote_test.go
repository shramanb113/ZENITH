package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
)

// Without --allow-remote a model cannot make the server fetch anything.
func TestAddressIsRefusedWithoutTheFlag(t *testing.T) {
	mgr, err := collections.New(collections.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.CloseAll()
	// With folders allowed too: index_folder must not take an address either.
	tools, handlers := buildToolsWith(mgr, toolOptions{AllowDirs: []string{t.TempDir()}})
	for _, tool := range tools {
		if tool.Name == "index_address" {
			t.Fatal("index_address is offered")
		}
	}
	if handlers["index_address"] != nil {
		t.Fatal("index_address has a handler")
	}
	s := &server{name: "test", version: "0.0.0", tools: tools, handlers: handlers}
	address := "https://example.invalid/org/repo"
	reply := call(t, s, "tools/call", 1, map[string]any{"name": "index_address",
		"arguments": map[string]any{"collection": "c", "address": address}})
	if said := fmt.Sprintf("%s", must(json.Marshal(reply))); !strings.Contains(said, "rror") {
		t.Fatalf("the call was served: %s", said)
	}
	if text, isErr := toolCallResult(t, call(t, s, "tools/call", 2, map[string]any{"name": "index_folder",
		"arguments": map[string]any{"collection": "c", "path": address}})); !isErr {
		t.Fatalf("index_folder took an address: %s", text)
	}
	if len(mgr.List()) != 0 {
		t.Error("a collection was made")
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestAddressWithTheFlag(t *testing.T) {
	_, run := harness(t, toolOptions{AllowRemote: true})
	for _, address := range []string{"file:///tmp/repo.git", "FILE:///C:/repo", "C:/some/folder"} {
		if text, isErr := run("index_address", map[string]any{"collection": "c", "address": address}); !isErr {
			t.Errorf("%s was accepted: %s", address, text)
		}
	}
	// A refused address leaves no collection behind.
	if text, isErr := run("index_address", map[string]any{"collection": "c", "address": "https://u:p@example.invalid/r"}); !isErr {
		t.Error(text)
	}
	if text, _ := run("list_collections", map[string]any{}); strings.Contains(text, "c (") {
		t.Error(text)
	}
}

func TestListDocumentsAndSearchOptions(t *testing.T) {
	_, run := harness(t, toolOptions{})
	for id, team := range map[string]string{"a": "x", "b": "y"} {
		if text, isErr := run("upsert_document", map[string]any{"collection": "c", "id": id,
			"text": "raft elects a leader " + id, "attrs": map[string]any{"team": team}}); isErr {
			t.Fatal(text)
		}
	}
	if text, isErr := run("list_documents", map[string]any{"collection": "c", "limit": 1}); isErr || !strings.Contains(text, "2 id(s), the first 1:\na") {
		t.Error(text)
	}
	text, isErr := run("search_collection", map[string]any{"collection": "c", "query": "leader",
		"sort": "team", "desc": true, "offset": 1, "limit": 1, "facets": []string{"team"}})
	if isErr || !strings.Contains(text, "2. a ") || !strings.Contains(text, "team: x (1), y (1)") {
		t.Error(text)
	}
}
