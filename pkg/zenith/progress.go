package zenith

import "context"

type progressKey struct{}

type noSentencesKey struct{}

// ContextWithoutSentenceVectors returns a context under which the calls that
// add documents make no sentence vectors, so that what is added can be searched
// sooner. Retrieve ranks those documents as it does under
// WithoutSentenceVectors until they are added again under a context without
// this: AddDir then re-adds the files that lack them.
func ContextWithoutSentenceVectors(ctx context.Context) context.Context {
	return context.WithValue(ctx, noSentencesKey{}, true)
}

func sentencesDeferred(ctx context.Context) bool {
	v, _ := ctx.Value(noSentencesKey{}).(bool)
	return v
}

// ContextWithProgress returns a context under which the calls that add
// documents (AddBatch, AddTransaction, AddFile, AddDir and their variants) tell
// fn how many passages are embedded so far. The counts are those of one commit:
// for AddDir they start again with every file. With a remote model or a GPU,
// AddDir adds several files at once, so their counts interleave. With the
// built-in model it also does, but reports one file after another. Calls to fn
// never overlap. AddDir with several files may call fn from other goroutines;
// otherwise it is called from the goroutine that adds. Cancelling the context
// stops the work. FileOnProgress, when given, takes precedence.
func ContextWithProgress(ctx context.Context, fn func(done, total int)) context.Context {
	return context.WithValue(ctx, progressKey{}, fn)
}
