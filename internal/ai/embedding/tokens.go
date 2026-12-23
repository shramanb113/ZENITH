package embedding

// TokenCounter is implemented by embedders whose model reads only a limited
// number of tokens. Callers use it to cut long texts into pieces the model can
// read whole. A TokenBudget of 0 means the limit is unknown.
type TokenCounter interface {
	CountTokens(text string) int
	TokenBudget() int
}

// CountTokens forwards to the wrapped embedder, or returns 0 if it cannot count.
func (c *CachingEmbedder) CountTokens(text string) int {
	if t, ok := c.base.(TokenCounter); ok {
		return t.CountTokens(text)
	}
	return 0
}

// TokenBudget forwards to the wrapped embedder, or returns 0 if it has none.
func (c *CachingEmbedder) TokenBudget() int {
	if t, ok := c.base.(TokenCounter); ok {
		return t.TokenBudget()
	}
	return 0
}
