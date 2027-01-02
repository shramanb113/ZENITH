package capi

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestSearchPaging(t *testing.T) {
	h, err := Open(":memory:", `{"bm25_only":true,"limit":3}`)
	if err != nil {
		t.Fatal(err)
	}
	defer Close(h)
	for i := range 20 {
		if err := Add(h, strconv.Itoa(i), "kettle water", ""); err != nil {
			t.Fatal(err)
		}
	}
	for opts, want := range map[string]int{
		`{"offset":1}`:            3, // the size the database was opened with
		`{"offset":1,"limit":-1}`: 3,
		`{"offset":1,"limit":` + strconv.Itoa(math.MaxInt) + `}`: 19,
	} {
		out, err := Search(h, "kettle", opts)
		if err != nil {
			t.Fatalf("%s: %v", opts, err)
		}
		var res []any
		if err := decode(out, &res); err != nil {
			t.Fatal(err)
		}
		if len(res) != want {
			t.Errorf("%s: %d results, want %d", opts, len(res), want)
		}
	}
}

func TestQueryCacheSizeZeroIsPassedOn(t *testing.T) {
	var o tuningOpts
	if err := decode(`{"query_cache":{"size":0}}`, &o); err != nil {
		t.Fatal(err)
	}
	if n := len(o.options()); n != 1 {
		t.Fatalf("%d options", n)
	}
}

func TestModelNeedsItsOtherFiles(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "labse"), 0o755)
	os.WriteFile(filepath.Join(dir, "labse", "model.onnx"), []byte("x"), 0o644)
	installed := func() any {
		t.Helper()
		out, err := listModels(`{"dir":` + strconv.Quote(dir) + `}`)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range out.([]map[string]any) {
			if m["id"] == "labse" {
				return m["installed"]
			}
		}
		t.Fatal("labse is not listed")
		return nil
	}
	if installed() != false {
		t.Error("installed with only model.onnx")
	}
	for _, f := range []string{"vocab.txt", "dense.safetensors"} {
		os.WriteFile(filepath.Join(dir, "labse", f), []byte("x"), 0o644)
	}
	if installed() != true {
		t.Error("not installed with every file")
	}
}

func TestSourcesDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	def := filepath.Join(home, ".zenith", "sdk")
	for _, dir := range []string{"", def, def + string(filepath.Separator)} {
		if got := (&collectionArgs{Dir: dir}).sourcesDir(); got != "" {
			t.Errorf("%q: %q", dir, got)
		}
	}
	other := t.TempDir()
	if got := (&collectionArgs{Dir: other}).sourcesDir(); got != filepath.Join(other, "sources") {
		t.Errorf("own folder: %q", got)
	}
}

// The dashboard must not go on using a collection opened with other settings.
func TestDashboardStoreReopensOnOtherSettings(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(func() { do(t, "collection_close", nil) })
	do(t, "collection_index", map[string]any{"dir": home, "embedder": "keyword", "collection": "c",
		"documents": []any{map[string]any{"id": "a", "text": "alpha"}}})
	store := &sdkStore{args: collectionArgs{Dir: home, Embedder: "keyword"}, dir: home}
	var before, after any
	if err := store.use("c", false, func(c *openCollection) error { before = c.db; return nil }); err != nil {
		t.Fatal(err)
	}
	store.args.RequireSemantic = true
	err := store.use("c", false, func(c *openCollection) error { after = c.db; return nil })
	if err == nil && after == before {
		t.Error("the collection opened without require_semantic was reused")
	}
}
