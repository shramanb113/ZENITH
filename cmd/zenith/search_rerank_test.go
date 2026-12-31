package main

import (
	"strings"
	"testing"
)

// --rerank alone means the default reranker. No model is installed in the
// test's home, so opening must fail by naming that model, or CGo in a build
// without it.
func TestSearch_RerankWithoutModelUsesDefault(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	writeFile(t, docs+"/a.txt", "zebra migration notes")
	runIndex(t, docs)

	prev := searchFlags
	t.Cleanup(func() { searchFlags = prev })
	searchFlags.rerank, searchFlags.rerankModel = true, ""

	err := searchCmd.RunE(searchCmd, []string{"zebra"})
	if err == nil {
		t.Fatal("search --rerank succeeded with no reranker installed")
	}
	msg := err.Error()
	if !strings.Contains(msg, `"ms-marco-MiniLM-L-6-v2" is not installed`) && !strings.Contains(msg, "CGo required") {
		t.Fatalf("search --rerank: %v", err)
	}
}
