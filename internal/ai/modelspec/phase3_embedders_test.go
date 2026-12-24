package modelspec

import "testing"

// The Phase 3 embedder candidates (Task 11), as their model cards and
// 1_Pooling/config.json state them.
func TestPhase3Embedders(t *testing.T) {
	want := []Spec{
		{
			ID: "snowflake-arctic-embed-s", Dims: 384, Pooling: PoolCLS,
			QueryPrefix: "Represent this sentence for searching relevant passages: ",
			ModelURL:    "https://huggingface.co/Snowflake/snowflake-arctic-embed-s/resolve/e596f507467533e48a2e17c007f0e1dacc837b33/onnx/model_int8.onnx",
		},
		{
			ID: "mxbai-embed-xsmall-v1", Dims: 384, Pooling: PoolMean,
			ModelURL:       "https://huggingface.co/mixedbread-ai/mxbai-embed-xsmall-v1/resolve/e6ac24e5d6efb8782b59de1647b3ececb4ece94e/onnx/model_int8.onnx",
			NoTokenTypeIDs: true, HiddenOutput: "token_embeddings",
		},
	}
	for _, w := range want {
		s, err := Lookup(w.ID)
		if err != nil {
			t.Errorf("Lookup(%q): %v", w.ID, err)
			continue
		}
		if s.Dims != w.Dims || s.Pooling != w.Pooling || s.QueryPrefix != w.QueryPrefix || s.DocPrefix != "" || s.ModelURL != w.ModelURL {
			t.Errorf("%s: %+v", w.ID, s)
		}
		// Both ship the bert-base-uncased vocabulary, so they use the bundled one.
		if s.VocabURL != "" || s.Cased || s.NoTokenTypeIDs != w.NoTokenTypeIDs || s.HiddenOutput != w.HiddenOutput || s.DenseURL != "" || s.HiddenDims != 0 {
			t.Errorf("%s: needs none of the multilingual fields: %+v", w.ID, s)
		}
	}
	if DefaultID != "gte-small" {
		t.Errorf("DefaultID changed to %q", DefaultID)
	}
}
