package zenith

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/shramanb113/ZENITH/internal/ingest/remote"
)

// FileRef picks the git branch or tag AddURL fetches. The default is the
// repository's default branch.
func FileRef(ref string) FileOption { return func(o *fileOptions) { o.ref = ref } }

// FileCacheDir sets the folder AddURL keeps its copies in. The default is
// ~/.zenith/sources.
func FileCacheDir(dir string) FileOption { return func(o *fileOptions) { o.cacheDir = dir } }

// IsURL reports whether arg is an address for AddURL and not a folder or file.
func IsURL(arg string) bool { return remote.IsURL(arg) }

// AddURL copies the source at address into a folder of its own and adds that
// folder as AddDir does. Running it again brings the copy and the index up to
// date, deletions included. DirReport.Dir is the copy, and ids are paths in it.
//
// Addresses are git repositories (https://, ssh://, file://, user@host:path),
// s3://bucket/folder, gs://bucket/folder and Azure blob storage
// (https://account.blob.core.windows.net/container). The copy is made by the
// installed git, aws, gsutil or azcopy with the login already set up for it:
// ZENITH never reads or stores a key. Web pages are not supported.
//
// AddURL runs programs with the caller's credentials. Do not pass it an address
// taken from untrusted text.
func (db *DB) AddURL(ctx context.Context, address string, opts ...FileOption) (DirReport, error) {
	if db == nil {
		return DirReport{}, errors.New("zenith: AddURL called on nil DB")
	}
	var o fileOptions
	for _, fn := range opts {
		fn(&o)
	}
	// The copy is held until it is indexed: another caller, here or in another
	// process, may want a different branch in the same folder.
	dir, release, err := remote.FetchHeld(ctx, address, remote.Options{Root: o.cacheDir, Ref: o.ref})
	if errors.Is(err, remote.ErrAddress) {
		return DirReport{}, fmt.Errorf("zenith: %w: %w", ErrInvalidOption, err)
	}
	if err != nil {
		return DirReport{}, prefixed(err)
	}
	defer release()
	opts = append(slices.Clone(opts), func(f *fileOptions) { f.ref, f.cacheDir = "", "" })
	rep, err := db.AddDir(ctx, dir, opts...)
	rep.Dir = dir
	return rep, err
}

func init() { remote.SharedLock = lockCopy }

// lockCopy takes the folder of a copy for one caller at a time, across
// processes, with the lock an index file is held by. It waits until ctx ends.
func lockCopy(ctx context.Context, dir string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return nil, err
	}
	for wait := 10 * time.Millisecond; ; wait = min(2*wait, 250*time.Millisecond) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		l, err := acquireLock(dir + "+zenith-copy") // "+" is in no folder name of a copy
		if err == nil {
			return l.release, nil
		}
		if !errors.Is(err, ErrLocked) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}
