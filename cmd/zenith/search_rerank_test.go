package main

import (
	"errors"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// --rerank alone means the default reranker. No model is installed in the
// test's home, so opening still fails, but not on the unset --rerank-model.
func TestSearch_RerankWithoutModelUsesDefault(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	writeFile(t, docs+"/a.txt", "zebra migration notes")
	runIndex(t, docs)

	prev := searchFlags
	t.Cleanup(func() { searchFlags = prev })
	searchFlags.rerank, searchFlags.rerankModel = true, ""

	err := searchCmd.RunE(searchCmd, []string{"zebra"})
	if errors.Is(err, zenith.ErrInvalidOption) {
		t.Fatalf("search --rerank: %v", err)
	}
}
