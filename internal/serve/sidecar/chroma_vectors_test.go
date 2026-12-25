package sidecar

import (
	"slices"
	"testing"
)

// A client that embeds queries itself sends only vectors; they are ranked
// against the vectors it sent with its documents.
func TestChromaQueryByVector(t *testing.T) {
	s := newColServer(t, Config{})
	const base = "/api/v2/tenants/default_tenant/databases/default_database/collections"
	call(t, s, "POST", base, `{"name":"docs"}`, nil)
	at := base + "/docs"
	if code := call(t, s, "POST", at+"/add", `{"ids":["a","b","c"],"documents":["apples","boats","clouds"],
		"metadatas":[{"k":1},{"k":2},{"k":2}],"embeddings":[[1,0,0],[0,2,0],[0,1,1]]}`, nil); code != 200 {
		t.Fatal("add", code)
	}
	query := func(body string) []string {
		t.Helper()
		var q chromaQueryResponse
		if code := call(t, s, "POST", at+"/query", body, &q); code != 200 {
			t.Fatalf("query %s: %d", body, code)
		}
		return q.IDs[0]
	}
	check := func(body string, want ...string) {
		t.Helper()
		if got := query(body); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", body, got, want)
		}
	}
	check(`{"query_embeddings":[[0,5,0]]}`, "b", "c", "a")
	check(`{"query_embeddings":[[0,5,0]],"n_results":1}`, "b")
	check(`{"query_embeddings":[[1,0,0]],"where":{"k":2}}`, "b", "c")

	// A document changed without a new vector is no longer ranked by the old one.
	call(t, s, "POST", at+"/upsert", `{"ids":["b"],"documents":["submarines"]}`, nil)
	check(`{"query_embeddings":[[0,5,0]]}`, "c", "a")
	// A new vector replaces the old one.
	call(t, s, "POST", at+"/upsert", `{"ids":["a"],"documents":["apples"],"embeddings":[[0,1,0]]}`, nil)
	check(`{"query_embeddings":[[0,5,0]]}`, "a", "c")
	call(t, s, "POST", at+"/delete", `{"ids":["a"]}`, nil)
	check(`{"query_embeddings":[[0,5,0]]}`, "c")

	if code := call(t, s, "POST", at+"/query", `{"query_embeddings":[[0,1]]}`, nil); code != 400 {
		t.Error("a vector of another size:", code)
	}

	// Deleting the collection takes its vectors with it.
	call(t, s, "DELETE", at, "", nil)
	call(t, s, "POST", base, `{"name":"docs"}`, nil)
	call(t, s, "POST", at+"/add", `{"ids":["a"],"documents":["apples"]}`, nil)
	if code := call(t, s, "POST", at+"/query", `{"query_embeddings":[[1,0,0]]}`, nil); code != 400 {
		t.Error("vectors outlived their collection:", code)
	}
}
