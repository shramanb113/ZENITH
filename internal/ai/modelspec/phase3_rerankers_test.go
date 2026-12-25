package modelspec

import "testing"

// The Phase 3 reranker candidates (design/AGENT_RETRIEVAL_PHASE3.md, Task 10).
func TestPhase3Rerankers(t *testing.T) {
	for id, url := range map[string]string{
		"ms-marco-MiniLM-L-12-v2":  "https://huggingface.co/Xenova/ms-marco-MiniLM-L-12-v2/resolve/42a4a787e30451cf9dbd09080c2a5b8dde332c1e/onnx/model_int8.onnx",
		"ms-marco-TinyBERT-L-2-v2": "https://huggingface.co/Xenova/ms-marco-TinyBERT-L-2-v2/resolve/b76bb5e1fefd66aa36cd108622d768e86c015ff1/onnx/model_int8.onnx",
	} {
		s, err := LookupReranker(id)
		if err != nil {
			t.Errorf("LookupReranker(%q): %v", id, err)
			continue
		}
		if s.ModelURL != url || s.SizeMB <= 0 || s.Description == "" {
			t.Errorf("%s: %+v", id, s)
		}
	}
	if DefaultRerankerID != "ms-marco-MiniLM-L-6-v2" {
		t.Errorf("DefaultRerankerID changed to %q", DefaultRerankerID)
	}
}
