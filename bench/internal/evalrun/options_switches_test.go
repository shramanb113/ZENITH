package evalrun

import (
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestKnobs_FileTerms(t *testing.T) {
	k, err := ParseOptions([]string{"-file-terms", "4"})
	if err != nil || k.retrieveOptions().FileTerms != 4 || k.record(zenith.ChunkOptions{})["file-terms"] != "4" {
		t.Fatalf("knobs %+v, err %v", k, err)
	}
	if err := k.check([]config{{name: "bm25"}}); err == nil {
		t.Error("-file-terms without a retrieve config was accepted")
	}
	if err := k.check([]config{{name: "retrieve", retrieve: true}}); err != nil {
		t.Error(err)
	}
}
