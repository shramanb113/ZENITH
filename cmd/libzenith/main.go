// Command libzenith builds ZENITH as a C shared library:
//
//	go build -buildmode=c-shared -o libzenith.so ./cmd/libzenith
//
// The whole ABI is two functions, so it stays stable as features are added:
//
//	char *zenith_call(const char *method, const char *args_json);
//	void  zenith_free(char *reply);
//
// See internal/capi for the methods. Every reply is JSON and must be released
// with zenith_free.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"os"
	"unsafe"

	"github.com/shramanb113/ZENITH/internal/capi"
)

// The library runs inside someone else's process: silent unless ZENITH_LOG is
// set to debug, info, warn or error.
func init() { capi.QuietLogs(os.Getenv("ZENITH_LOG")) }

//export zenith_call
func zenith_call(method, argsJSON *C.char) *C.char {
	return C.CString(capi.Call(C.GoString(method), C.GoString(argsJSON)))
}

//export zenith_free
func zenith_free(p *C.char) {
	C.free(unsafe.Pointer(p))
}

func main() {}
