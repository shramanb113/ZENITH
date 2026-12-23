package evalrun

import (
	"context"
	"slices"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestRunFiles_RetrieveRanksFiles(t *testing.T) {
	got := citationFiles([]zenith.Citation{
		{ID: "b.go#c1", Attrs: map[string]any{"file": "b.go"}},
		{ID: "a.go#c0", Attrs: map[string]any{"file": "a.go"}},
		{ID: "b.go#c0", Attrs: map[string]any{"file": "b.go"}},
		{ID: "loose"},
	})
	if want := []string{"b.go", "a.go"}; !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}

	// Against the library, so that citations really carry the file.
	code, err := dataset.LoadCode("../dataset/testdata/code", "test")
	if err != nil {
		t.Fatal(err)
	}
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, _, err := addFiles(context.Background(), db, code.Snapshots["v1"]); err != nil {
		t.Fatal(err)
	}
	c, err := parseConfig("retrieve")
	if err != nil {
		t.Fatal(err)
	}
	ranked, tokens, err := searchFiles(context.Background(), db, c, Knobs{}, "session token refresh fails")
	if err != nil {
		t.Fatal(err)
	}
	if len(ranked) == 0 || ranked[0] != "auth.go" || tokens <= 0 {
		t.Errorf("ranked = %v (%d tokens), want auth.go first", ranked, tokens)
	}
}
