package evalrun

import (
	"context"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
)

func TestRunFiles_FixtureBM25(t *testing.T) {
	code, err := dataset.LoadCode("../dataset/testdata/code", "test")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := RunFiles(context.Background(), FileOptions{Code: code, WorkDir: t.TempDir(), Configs: []string{"bm25"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Dataset != "code" || rep.Docs != 4 || len(rep.Results) != 1 {
		t.Fatalf("report %+v", rep)
	}
	r := rep.Results[0]
	if len(r.QueryIDs) != 2 || r.Mean[Recall10] != 1 || r.Mean[MRR10] != 1 {
		t.Fatalf("recall %v mrr %v over %v", r.Mean[Recall10], r.Mean[MRR10], r.QueryIDs)
	}
	if r.Bytes <= 0 || r.IndexSeconds <= 0 {
		t.Errorf("cost not measured: bytes %d index %v", r.Bytes, r.IndexSeconds)
	}
}
