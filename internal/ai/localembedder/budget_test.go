package localembedder

import "testing"

func TestTokenBudget_SubtractsDocPrefix(t *testing.T) {
	tok, err := newTokenizerFromBytes(vocabFile(t), false)
	if err != nil {
		t.Fatal(err)
	}
	e := &Embedder{spec: Spec{DocPrefix: "passage: "}, tok: tok, window: defaultWindow}
	if got, want := e.TokenBudget(), defaultWindow-2-2; got != want { // "passage" and ":"
		t.Fatalf("TokenBudget = %d, want %d", got, want)
	}
}
