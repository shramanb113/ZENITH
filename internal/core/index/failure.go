package index

import "fmt"

// A panic in a job that was changing the index or its files may have left
// either half done, so nothing more is written: the journal of the caller and
// the last committed manifest are what the next open reads.

// OnPanic sets what is told when the engine stops writing. Set it before the
// engine is used.
func (e *Engine) OnPanic(fn func(error)) { e.onPanic = fn }

func (e *Engine) fail(err error) {
	e.failed.CompareAndSwap(nil, &err)
	if e.onPanic != nil {
		e.onPanic(err)
	}
}

// writable is the error every write returns once the engine has failed.
func (e *Engine) writable() error {
	if p := e.failed.Load(); p != nil {
		return fmt.Errorf("index: writes stopped after %w", *p)
	}
	return nil
}
