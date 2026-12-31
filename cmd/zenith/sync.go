package main

// sync.go — bringing an index into agreement with a directory.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
	"github.com/shramanb113/ZENITH/internal/ingest/reconcile"
	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// indexSummary says what a run did, in files.
type indexSummary struct {
	Indexed      int      // files read and added or updated
	Unchanged    int      // files skipped because neither they nor the index changed
	Removed      int      // documents dropped because their file is gone
	GoneSources  []string // the vanished files
	Skipped      int      // files with nothing to search (empty, binary, too large)
	SkippedNotes []string // "name: reason" for each
	Failed       int      // files that could not be indexed
	Failures     []string // "path: reason" for each
}

// pathExists is the one rule for whether an indexed file is gone: everything
// that hides or deletes documents on that account uses it.
var pathExists = filePresent(os.Stat)

// filePresent reports whether a path may still be there: only a certain "does
// not exist", or a parent that is now a file, says otherwise. Windows says "does
// not exist" for an unplugged drive or a share that cannot be reached too, so
// the volume must answer as well.
func filePresent(stat func(string) (os.FileInfo, error)) func(string) bool {
	return func(path string) bool {
		if _, err := stat(path); !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return true
		}
		_, err := stat(filepath.VolumeName(path) + string(filepath.Separator))
		return err != nil
	}
}

// indexDirectory makes the index agree with dir: new and changed files are
// indexed, unchanged ones are skipped, and documents of files that no longer
// exist are removed. Skipping trusts the content-hash cache only for files the
// index actually holds, so a file that vanished and came back is indexed again.
// An unchanged file whose passages lack sentence vectors is indexed again too.
// progress, if non-nil, is called as files are indexed.
func indexDirectory(ctx context.Context, db *zenith.DB, alog *activitylog.Logger, dir string, attrs zenith.Attrs,
	hashes *fileindex.Index, progress func(n int64, path string)) (indexSummary, error) {

	var sum indexSummary
	abs, err := filepath.Abs(dir)
	if err != nil {
		return sum, err
	}
	abs = crawler.TrueCase(abs)

	held := reconcile.IndexedSources(db, abs, pathExists)

	var (
		indexed   atomic.Int64
		unchanged atomic.Int64
		mu        sync.Mutex
	)
	counted := &countingIndexer{inner: dbIndexer{db: db, attrs: attrs}, n: &indexed, quiet: progress == nil, onAdd: progress}
	w, err := crawler.NewWatcher(counted, alog)
	if err != nil {
		return sum, err
	}
	defer w.Close()
	w.SetWorkers(db.IndexWorkers())
	registerFileIndexers(w, dbFileIndexer{db: db, attrs: attrs, root: crawler.TrueCase(abs), log: alog})
	w.SetOnFileIndexed(func(path string) {
		n := indexed.Add(1)
		if progress != nil {
			progress(n, path)
		}
	})
	w.SetOnFileError(func(path string, err error) {
		mu.Lock()
		if errors.Is(err, crawler.ErrNotIndexable) {
			sum.Skipped++
			sum.SkippedNotes = append(sum.SkippedNotes, filepath.Base(path)+": "+strings.TrimPrefix(err.Error(), crawler.ErrNotIndexable.Error()+": "))
			mu.Unlock()
			return
		}
		sum.Failed++
		sum.Failures = append(sum.Failures, path+": "+err.Error())
		mu.Unlock()
	})
	if hashes != nil {
		w.SetSkipFile(func(p string) bool {
			if held[p] && hashes.IsUpToDate(p) && !db.LacksSentenceVectors(p) {
				unchanged.Add(1)
				return true
			}
			return false
		})
		w.SetAfterFile(func(p string) { _ = hashes.Mark(p) })
	}

	if err := w.IndexDir(ctx, abs); err != nil {
		return sum, err
	}

	res, err := reconcile.Sweep(ctx, db, abs, pathExists)
	if err != nil {
		return sum, err
	}
	copies, err := reconcile.Respelled(ctx, db, abs, readDocument(db), true)
	if err != nil {
		return sum, err
	}
	if hashes != nil {
		for _, gone := range append(copies.GoneSources, res.GoneSources...) {
			hashes.Remove(gone)
		}
	}
	sum.Indexed = int(indexed.Load())
	sum.Unchanged = int(unchanged.Load())
	sum.Removed = res.RemovedDocs + copies.RemovedDocs
	sum.GoneSources = res.GoneSources
	if len(res.GoneSources) > 0 {
		alog.Log("PRUNED", filepath.Base(abs)+": "+itoa(len(res.GoneSources))+" vanished file(s)")
	}
	return sum, nil
}

// readDocument is the reconcile.Document of db.
func readDocument(db *zenith.DB) reconcile.Document {
	return func(id string) (map[string]any, string) {
		attrs, _ := db.GetAttrs(id)
		text, _, _ := db.Get(id)
		return attrs, text
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

// syncStale removes documents of files that vanished from dirs while nothing
// was watching them, and reports how many. A watcher only sees deletions that
// happen while it runs; this closes the gap at startup.
func syncStale(ctx context.Context, db *zenith.DB, dirs []string) (removedFiles int) {
	hashes, _ := fileindex.Open(effectiveFileHashPath())
	for _, d := range dirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		res, err := reconcile.Sweep(ctx, db, crawler.TrueCase(abs), pathExists)
		if err != nil {
			continue
		}
		removedFiles += len(res.GoneSources)
		if hashes != nil {
			for _, g := range res.GoneSources {
				hashes.Remove(g)
			}
		}
	}
	if hashes != nil {
		_ = hashes.Save()
	}
	return removedFiles
}
