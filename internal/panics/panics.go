// Package panics keeps a panic on a goroutine from ending the process.
package panics

import (
	"fmt"
	"log/slog"
	"runtime/debug"
)

// Recover stops a panic, logs it with its stack, and hands it to then as an
// error so that whoever is waiting is told. Defer it directly:
//
//	defer panics.Recover("where", func(err error) { ... })
//
// then may be nil. It must not be called with a lock held that the panicking
// code did not release with a defer.
func Recover(where string, then func(err error)) {
	r := recover()
	if r == nil {
		return
	}
	slog.Error("zenith: recovered a panic", "where", where, "panic", r, "stack", string(debug.Stack()))
	if then != nil {
		then(fmt.Errorf("%s: panic: %v", where, r))
	}
}
