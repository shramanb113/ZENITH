package zenith

import "context"

type progressKey struct{}

// ContextWithProgress returns a context under which the calls that add
// documents (AddBatch, AddTransaction, AddFile, AddDir and their variants) tell
// fn how many passages are embedded so far. The counts are those of one commit:
// for AddDir they start again with every file. fn is called from the goroutine
// that adds, and cancelling the context stops the work. FileOnProgress, when
// given, takes precedence.
func ContextWithProgress(ctx context.Context, fn func(done, total int)) context.Context {
	return context.WithValue(ctx, progressKey{}, fn)
}
