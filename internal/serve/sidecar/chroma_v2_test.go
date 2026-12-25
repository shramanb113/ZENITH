package sidecar

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// textVector is a query as the documented Chroma embedding function sends it.
func textVector(text string) []int {
	var v []int
	for _, b := range []byte(vectorTextMark + text) {
		v = append(v, int(b))
	}
	return v
}

// The requests chromadb 3.5.0 makes, in order.
func TestChromaV2(t *testing.T) {
	s := newColServer(t, Config{})
	const base = "/api/v2/tenants/default_tenant/databases/default_database/collections"
	for _, path := range []string{"/api/v2/heartbeat", "/api/v2/version", "/api/v2/auth/identity", "/api/v2/pre-flight-checks",
		// The Python client refuses to start without these two.
		"/api/v2/tenants/default_tenant", "/api/v2/tenants/default_tenant/databases/default_database"} {
		if code := call(t, s, "GET", path, "", nil); code != 200 {
			t.Errorf("GET %s: %d", path, code)
		}
	}
	var col chromaCollectionV2
	if code := call(t, s, "POST", base, `{"name":"docs","get_or_create":true}`, &col); code != 200 || col.Name != "docs" || uuid.Validate(col.ID) != nil || col.Configuration == nil {
		t.Fatalf("create: %d %+v", code, col)
	}
	at := base + "/" + col.ID
	if code := call(t, s, "POST", at+"/add",
		`{"ids":["a","b"],"documents":["refunds take thirty days","penguins live south"],"metadatas":[{"t":"x"},null],"embeddings":[[0.5],[0.5]]}`, nil); code != 200 {
		t.Fatal("add", code)
	}
	call(t, s, "POST", at+"/upsert", `{"ids":["c"],"documents":["shipping takes a week"]}`, nil)
	var n int
	if call(t, s, "GET", at+"/count", "", &n); n != 3 {
		t.Errorf("count %d", n)
	}

	body, _ := json.Marshal(map[string]any{"query_embeddings": [][]int{textVector("penguins")}, "n_results": 1})
	var q chromaQueryResponse
	if code := call(t, s, "POST", at+"/query", string(body), &q); code != 200 || len(q.IDs) != 1 || len(q.IDs[0]) != 1 || q.IDs[0][0] != "b" {
		t.Errorf("query: %d %+v", code, q)
	}
	if code := call(t, s, "POST", at+"/query", `{"query_embeddings":[[0.1,0.2]]}`, nil); code != 400 {
		t.Error("a real embedding must be refused:", code)
	}

	var g chromaGetResponse
	call(t, s, "POST", at+"/get", `{"where":{"t":"x"}}`, &g)
	if len(g.IDs) != 1 || g.IDs[0] != "a" {
		t.Errorf("get where: %v", g.IDs)
	}
	call(t, s, "POST", at+"/get", `{"limit":1,"offset":1}`, &g)
	if len(g.IDs) != 1 || g.IDs[0] != "b" {
		t.Errorf("get page: %v", g.IDs)
	}

	if code := call(t, s, "POST", at+"/delete", `{}`, nil); code != 400 {
		t.Error("an empty delete must be refused:", code)
	}
	var del struct{ Deleted int }
	if call(t, s, "POST", at+"/delete", `{"where":{"t":"x"}}`, &del); del.Deleted != 1 {
		t.Errorf("delete where: %d", del.Deleted)
	}
	if call(t, s, "GET", at+"/count", "", &n); n != 2 {
		t.Errorf("count after delete %d", n)
	}

	if code := call(t, s, "GET", "/api/v2/tenants/other/databases/default_database/collections", "", nil); code != 404 {
		t.Error("another tenant:", code)
	}
	if code := call(t, s, "DELETE", base+"/docs", "", nil); code != 200 {
		t.Error("delete collection:", code)
	}
	if code := call(t, s, "GET", at, "", nil); code != 404 {
		t.Error("deleted collection:", code)
	}
}
