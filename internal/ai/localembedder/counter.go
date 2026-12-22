package localembedder

// NewWordPieceCounter returns a function that counts the tokens a model with
// this vocabulary sees in a text, without [CLS] and [SEP]. It needs no model,
// so it also works in builds without CGo.
func NewWordPieceCounter(vocab []byte, cased bool) (func(string) int, error) {
	t, err := newTokenizerFromBytes(vocab, cased)
	if err != nil {
		return nil, err
	}
	return t.count, nil
}

func (t *tokenizer) count(text string) int {
	return len(t.wordpieceTokenize(t.normalize(text)))
}

// CountTokens returns the number of tokens in text, without the model's DocPrefix.
func (e *Embedder) CountTokens(text string) int { return e.tok.count(text) }

// TokenBudget is how many tokens of a document fit the model's window, after
// [CLS], [SEP] and the model's DocPrefix.
func (e *Embedder) TokenBudget() int {
	return e.window - 2 - e.tok.count(e.spec.DocPrefix)
}
