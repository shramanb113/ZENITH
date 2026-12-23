//go:build !windows

package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"unsafe"

	"github.com/shramanb113/ZENITH/internal/capi"
)

// Outside Windows, Go reads the environment once, when the library is loaded.
// The host program (Python's os.environ, Node's process.env) changes the C
// library's copy, so read that one.
func init() {
	capi.Getenv = func(name string) string {
		n := C.CString(name)
		defer C.free(unsafe.Pointer(n))
		return C.GoString(C.getenv(n))
	}
}
