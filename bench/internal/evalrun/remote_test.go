package evalrun

import "testing"

// An index built through Ollama has no model files on disk, and must still be
// reusable: the paired old/new runs would otherwise embed every corpus twice.
func TestKeyFor_OllamaModelIsKnown(t *testing.T) {
	k, known := keyFor(Options{Model: "ollama:nomic-embed-text", Commit: "abc"}, config{}, "input")
	if !known || k.Model != "ollama:nomic-embed-text" {
		t.Fatalf("keyFor = %+v, known %v", k, known)
	}
}

func TestOllamaModel(t *testing.T) {
	if name, ok := ollamaModel("ollama:nomic-embed-text"); !ok || name != "nomic-embed-text" {
		t.Errorf("ollama id: %q, %v", name, ok)
	}
	if _, ok := ollamaModel("gte-small"); ok {
		t.Error("a registry id was taken for an Ollama model")
	}
}
