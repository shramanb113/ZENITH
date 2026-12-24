package capi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func callOK(t *testing.T, method, args string) map[string]any {
	t.Helper()
	var r struct {
		OK     bool
		Result any
		Error  string
	}
	if err := json.Unmarshal([]byte(Call(method, args)), &r); err != nil || !r.OK {
		t.Fatalf("%s: %v %s", method, err, r.Error)
	}
	m, _ := r.Result.(map[string]any)
	return m
}

func TestJob_ProgressAndCancel(t *testing.T) {
	h, err := Open(":memory:", `{"bm25_only":true}`)
	if err != nil {
		t.Fatal(err)
	}
	defer Close(h)
	docs := make([]string, 300)
	for i := range docs {
		docs[i] = fmt.Sprintf(`{"id":"d%d","text":"note %d"}`, i, i)
	}
	add := func(job any) string {
		return Call("add_many", fmt.Sprintf(`{"handle":%d,"job":%v,"docs":[%s]}`, h, job, strings.Join(docs, ",")))
	}

	stopped := callOK(t, "job_start", "{}")["job"]
	callOK(t, "job_cancel", fmt.Sprintf(`{"job":%v}`, stopped))
	if got := add(stopped); !strings.Contains(got, `"code":"cancelled"`) {
		t.Fatalf("cancelled job: %s", got)
	}
	if n, _ := Count(h); n != 0 {
		t.Fatalf("a cancelled batch stored %d documents", n)
	}

	job := callOK(t, "job_start", "{}")["job"]
	if got := add(job); !strings.Contains(got, `"ok":true`) {
		t.Fatal(got)
	}
	st := callOK(t, "job_status", fmt.Sprintf(`{"job":%v}`, job))
	if st["done"] != 300.0 || st["total"] != 300.0 || st["seq"].(float64) < 2 {
		t.Fatalf("status %v", st)
	}
	callOK(t, "job_end", fmt.Sprintf(`{"job":%v}`, job))
	if got := Call("job_status", fmt.Sprintf(`{"job":%v}`, job)); !strings.Contains(got, `"ok":false`) {
		t.Fatalf("an ended job still answers: %s", got)
	}

	// A folder under a cancelled job reports it, and is not a list of failed files.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	stopped = callOK(t, "job_start", "{}")["job"]
	callOK(t, "job_cancel", fmt.Sprintf(`{"job":%v}`, stopped))
	opts, _ := json.Marshal(map[string]any{"dir": t.TempDir(), "collection": "c", "embedder": "keyword", "path": dir})
	if got := Call("collection_index", fmt.Sprintf(`{"job":%v,"options":%s}`, stopped, opts)); !strings.Contains(got, `"code":"cancelled"`) {
		t.Fatalf("cancelled folder: %s", got)
	}
}
