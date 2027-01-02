// Package sharedfile reads a user's files without getting in their way.
//
// Windows refuses to delete, rename or save over a file while anyone has it
// open without delete sharing, which is how os.Open opens it. Indexing must
// not make a user's file "in use", so it reads through this package. Elsewhere
// it is the same as package os.
package sharedfile

import (
	"io"
	"os"
)

// ReadFile is os.ReadFile through Open.
func ReadFile(path string) ([]byte, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// OpenSized opens path and reports its size, for readers that need an
// io.ReaderAt such as zip and PDF.
func OpenSized(path string) (*os.File, int64, error) {
	f, err := Open(path)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}
