package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
)

func TestMCPBadInput(t *testing.T) {
	root := t.TempDir()
	mgr, err := collections.New(collections.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.CloseAll()
	defs, handlers := buildToolsWith(mgr, toolOptions{AllowDirs: []string{root}})
	s := &server{tools: defs, handlers: handlers}

	var out bytes.Buffer
	if err := s.run(context.Background(), strings.NewReader("not json\n[1]\n"), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	for i, code := range []string{"-32700", "-32600"} {
		if !strings.Contains(lines[i], `"id":null`) || !strings.Contains(lines[i], code) {
			t.Errorf("line %d: %s", i, lines[i])
		}
	}

	call := func(tool, args string) (string, bool) {
		return handlers[tool](context.Background(), json.RawMessage(args))
	}
	if msg, _ := call("search_collection", ""); strings.Contains(msg, "EOF") {
		t.Errorf("missing arguments: %s", msg)
	}
	if msg, isErr := call("index_folder", `{"collection":"c","path":"x","recurse":true}`); !isErr || !strings.Contains(msg, "recurse") {
		t.Errorf("unknown argument: %s", msg)
	}
	if msg, _ := call("index_folder", `{"collection":"c","path":`+quoted(filepath.Join(root, "gone"))+`}`); !strings.Contains(msg, "does not exist") {
		t.Errorf("missing folder: %s", msg)
	}
	if msg, isErr := call("upsert_document", `{"collection":"fresh","id":"a||c0","text":"x"}`); !isErr {
		t.Errorf("reserved id accepted: %s", msg)
	}
	if n := len(mgr.List()); n != 0 {
		t.Errorf("a failed upsert left %d collection(s)", n)
	}
	call("upsert_document", `{"collection":"kw","id":"a","text":"hello there"}`)
	if msg, _ := call("search_collection", `{"collection":"kw","query":"hello"}`); !strings.Contains(msg, "keyword search only") {
		t.Errorf("no notice: %s", msg)
	}
}

func quoted(s string) string { b, _ := json.Marshal(s); return string(b) }
