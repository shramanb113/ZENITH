package main

import (
	"io"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/ai/modelspec"
)

// The default model is refused only by a binary that really carries it.
func TestPullDefaultModel(t *testing.T) {
	wasBundled, wasFetch := modelBundled, fetchAssets
	t.Cleanup(func() { modelBundled, fetchAssets = wasBundled, wasFetch })
	var fetched []string
	fetchAssets = func(_ io.Writer, spec modelspec.Spec, _, _ string) error {
		fetched = append(fetched, spec.ID)
		return nil
	}
	id := localembedder.BundledID()

	modelBundled = func() bool { return true }
	if err := modelsPullCmd.RunE(modelsPullCmd, []string{id}); err != nil || len(fetched) != 0 {
		t.Fatalf("bundled: fetched %v, %v", fetched, err)
	}

	modelBundled = func() bool { return false }
	err := modelsPullCmd.RunE(modelsPullCmd, []string{id})
	if cgoBuild && (err != nil || len(fetched) != 1 || fetched[0] != id) {
		t.Fatalf("not bundled: fetched %v, %v", fetched, err)
	}
	if !cgoBuild && err == nil {
		t.Fatal("a build without CGo cannot use the model and must say so")
	}
}
