package analysis

import "testing"

// Prefix completion is the user's own word finished, not a synonym of it: the
// two must be told apart, because only synonyms are discounted.
func TestAnalyzeQuery_TellsResolvedTermsFromSynonyms(t *testing.T) {
	fst := NewFSTDictionary()
	if err := fst.Build([]string{"tokenizer"}); err != nil {
		t.Fatal(err)
	}
	a := NewStandardAnalyzer()
	a.SetFST(fst)
	types := map[string]TokenType{}
	for _, tok := range a.AnalyzeQuery("token") {
		types[tok.Term] = tok.Type
	}
	if types["token"] != WORD || types["tokenizer"] != RESOLVED || types["word"] != SYNONYM {
		t.Fatalf("types = %v, want token WORD, tokenizer RESOLVED, word SYNONYM", types)
	}
}
