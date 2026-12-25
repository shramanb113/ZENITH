package sidecar

import (
	"reflect"
	"testing"
)

func TestChroma_Update(t *testing.T) {
	s := newColServer(t, Config{})
	const base = "/api/v2/tenants/default_tenant/databases/default_database/collections"
	call(t, s, "POST", base, `{"name":"docs"}`, nil)
	at := base + "/" + chromaID("docs")
	call(t, s, "POST", at+"/add", `{"ids":["a","b"],"documents":["refunds take thirty days","penguins live south"],"metadatas":[{"t":"x","n":1},{"t":"y"}]}`, nil)

	// New text keeps the metadata; an id that is not there is not added.
	if code := call(t, s, "POST", at+"/update", `{"ids":["a","zz"],"documents":["refunds close after sixty days","ghost"]}`, nil); code != 200 {
		t.Fatal("update text:", code)
	}
	// New metadata merges, null removes a key, and the text stays.
	if code := call(t, s, "POST", at+"/update", `{"ids":["a"],"metadatas":[{"n":null,"u":true}]}`, nil); code != 200 {
		t.Fatal("update metadata:", code)
	}
	var g chromaGetResponse
	call(t, s, "POST", at+"/get", `{}`, &g)
	if !reflect.DeepEqual(g.IDs, []string{"a", "b"}) {
		t.Fatalf("ids: %v", g.IDs)
	}
	if *g.Documents[0] != "refunds close after sixty days" {
		t.Errorf("text: %q", *g.Documents[0])
	}
	if want := (map[string]any{"t": "x", "u": true}); !reflect.DeepEqual(g.Metadatas[0], want) {
		t.Errorf("metadata: %v", g.Metadatas[0])
	}
}

// The Python client picks its exception class from the "error" field.
func TestChroma_ErrorNames(t *testing.T) {
	s := newColServer(t, Config{})
	call(t, s, "POST", "/api/v1/collections", `{"name":"docs"}`, nil)
	var e struct{ Error, Message string }
	if call(t, s, "GET", "/api/v1/collections/nope", "", &e); e.Error != "NotFoundError" || e.Message == "" {
		t.Errorf("missing: %+v", e)
	}
	if call(t, s, "POST", "/api/v1/collections", `{"name":"docs"}`, &e); e.Error != "UniqueConstraintError" {
		t.Errorf("duplicate: %+v", e)
	}
}
