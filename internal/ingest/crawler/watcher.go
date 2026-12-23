package crawler

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
)

const indexWorkers = 4 // concurrent workers for IndexDir

// Indexer is the interface the Watcher calls when a file needs to be indexed
// or removed. index.Engine satisfies this interface.
type Indexer interface {
	Add(ctx context.Context, id string, text string) error
	Remove(ctx context.Context, id string) error
}

// PrefixRemover is implemented by indexers that can remove every document
// whose ID starts with a prefix in one call (index.Engine.RemoveByIDPrefix).
// A FileIndexer (PDF, image) stores one document per chunk as
// "<docID>#p<page>#c<chunk>", not one document at id == docID, so a
// plain Remove(docID) is a no-op for that file's content: the Watcher checks
// for this interface to clean up chunked files correctly instead.
type PrefixRemover interface {
	RemoveByIDPrefix(ctx context.Context, prefix string) (int, error)
}

// FileIndexer handles files that require special extraction (PDFs, images)
// rather than plain text via ExtractText. Both arguments are the same absolute path.
type FileIndexer interface {
	Index(ctx context.Context, docID, filePath string) (int, error)
}

// chunkIDPrefix is the prefix every chunk ID a FileIndexer writes for docID
// starts with (see internal/ingest/pdf and internal/ingest/image's Index methods).
func chunkIDPrefix(docID string) string { return docID + "#" }

// Watcher walks a directory tree, indexes every supported file, then keeps
// the index current by watching for fsnotify events (create, write, rename,
// remove). All file reads go through ExtractText so every format gets proper
// text extraction. Rich formats (PDF, images) are dispatched to registered
// FileIndexers rather than the plain-text path.
//
// IndexDir uses a fixed worker pool to parallelise the I/O-bound parts
// (Nerve gRPC calls for PDFs/images) while the in-memory engine write
// operations serialise naturally on their own locks.
type Watcher struct {
	indexer       Indexer
	fileIndexers  map[string]FileIndexer
	onFileIndexed func(path string)
	skipFile      func(absPath string) bool // return true → skip this file
	afterFile     func(absPath string)      // called after successful index
	onFileError   func(path string, err error) // called for a file that failed to index
	watcher       *fsnotify.Watcher
	logger        *activitylog.Logger
	mu            sync.Mutex
	watching      map[string]struct{}
}

// NewWatcher creates a Watcher backed by indexer.
// An optional logger may be supplied; if omitted a no-op logger is used.
func NewWatcher(indexer Indexer, logger ...*activitylog.Logger) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	var l *activitylog.Logger
	if len(logger) > 0 && logger[0] != nil {
		l = logger[0]
	} else {
		l = activitylog.Noop()
	}
	return &Watcher{
		indexer:      indexer,
		fileIndexers: make(map[string]FileIndexer),
		watcher:      fw,
		logger:       l,
		watching:     make(map[string]struct{}),
	}, nil
}

// IndexDir performs a one-time, recursive walk of dir, indexing every supported
// file. It uses a worker pool of indexWorkers goroutines so that I/O-heavy
// operations (Nerve gRPC calls for PDFs/images) overlap rather than serialise.
// Engine write operations are still serial — the lock inside AddBatch/Add
// handles concurrency safely.
func (w *Watcher) IndexDir(ctx context.Context, dir string) error {
	// Collect all supported files first, then dispatch in parallel.
	var files []string
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			slog.Warn("crawler: walk error", "path", path, "error", err)
			return nil
		}
		if !d.IsDir() && SupportedExt(filepath.Ext(path)) {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}

	workers := min(indexWorkers, len(files))
	jobs := make(chan string, len(files))
	for _, f := range files {
		jobs <- f
	}
	close(jobs)

	type result struct{ err error }
	results := make(chan result, len(files))

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for path := range jobs {
				results <- result{w.indexFile(ctx, path)}
			}
		}()
	}

	wg.Wait()
	close(results)

	for r := range results {
		if r.err != nil {
			return r.err
		}
	}
	return nil
}

// Watch starts watching dir (and all subdirectories discovered during the
// initial walk) for file-system changes. It blocks until ctx is cancelled.
func (w *Watcher) Watch(ctx context.Context, dir string) error {
	if err := w.watchTree(dir); err != nil {
		return err
	}

	slog.Info("crawler: watching directory", "dir", dir)

	for {
		select {
		case <-ctx.Done():
			return w.watcher.Close()

		case event, ok := <-w.watcher.Events:
			if !ok {
				return nil
			}
			w.handleEvent(ctx, event)

		case err, ok := <-w.watcher.Errors:
			if !ok {
				return nil
			}
			slog.Warn("crawler: fsnotify error", "error", err)
		}
	}
}

// WatchMultiple registers all dirs with the fsnotify watcher, then runs a
// single shared event loop until ctx is cancelled. Use this instead of
// calling Watch concurrently when you want to watch several directories.
func (w *Watcher) WatchMultiple(ctx context.Context, dirs []string) error {
	for _, dir := range dirs {
		if err := w.watchTree(dir); err != nil {
			return err
		}
		slog.Info("crawler: watching directory", "dir", dir)
	}

	for {
		select {
		case <-ctx.Done():
			return w.watcher.Close()
		case event, ok := <-w.watcher.Events:
			if !ok {
				return nil
			}
			w.handleEvent(ctx, event)
		case err, ok := <-w.watcher.Errors:
			if !ok {
				return nil
			}
			slog.Warn("crawler: fsnotify error", "error", err)
		}
	}
}

// Close releases the underlying fsnotify watcher.
func (w *Watcher) Close() error {
	return w.watcher.Close()
}

// RegisterFileIndexer registers fi as the handler for files with the given extension.
// ext must include the leading dot (e.g. ".pdf"). Overwrites any prior registration.
func (w *Watcher) RegisterFileIndexer(ext string, fi FileIndexer) {
	w.fileIndexers[strings.ToLower(ext)] = fi
}

// SetOnFileIndexed registers a callback invoked after a rich-format file (PDF,
// image) is successfully indexed. Use this to count such files separately from
// the text-file path that goes through Indexer.Add.
func (w *Watcher) SetOnFileIndexed(fn func(path string)) {
	w.onFileIndexed = fn
}

// SetSkipFile registers a predicate called before each file is indexed.
// If it returns true the file is silently skipped. Use this to wire in
// content-hash deduplication (fileindex.Index.IsUpToDate).
// SetOnFileError registers a callback for a file that could not be indexed.
// With one set, a failing file is reported there and the run carries on;
// without it, IndexDir returns the first plain-text failure as before.
func (w *Watcher) SetOnFileError(fn func(path string, err error)) {
	w.onFileError = fn
}

func (w *Watcher) SetSkipFile(fn func(absPath string) bool) {
	w.skipFile = fn
}

// SetAfterFile registers a callback invoked after each file is successfully
// indexed. Use this to persist a content-hash record after indexing.
func (w *Watcher) SetAfterFile(fn func(absPath string)) {
	w.afterFile = fn
}

// ─── Internal ──────────────────────────────────────────────────────────────────

// forgetDirs drops the watches on a removed or renamed directory and on those
// beneath it. A watch left behind would keep reporting under the old name, and
// would stop a new directory of that name from being watched.
func (w *Watcher) forgetDirs(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for dir := range w.watching {
		if dir == path || strings.HasPrefix(dir, path+string(filepath.Separator)) {
			_ = w.watcher.Remove(dir) // fails when fsnotify already dropped it
			delete(w.watching, dir)
		}
	}
}

func (w *Watcher) handleEvent(ctx context.Context, event fsnotify.Event) {
	path := event.Name
	ext := strings.ToLower(filepath.Ext(path))

	switch {
	case event.Has(fsnotify.Create):
		info, err := os.Stat(path)
		if err != nil {
			return
		}
		if info.IsDir() {
			// A renamed or moved-in folder is one event: its files and
			// subfolders get none of their own. Watch first, so that nothing
			// written while indexing is missed.
			if err := w.watchCreatedDir(path); err != nil {
				slog.Warn("crawler: watching a new directory failed", "path", path, "error", err)
			}
			if err := w.IndexDir(ctx, path); err != nil {
				slog.Warn("crawler: indexing a new directory failed", "path", path, "error", err)
			}
			return
		}
		if !SupportedExt(ext) {
			return
		}
		slog.Info("crawler: indexing new file", "path", path)
		if err := w.indexFile(ctx, path); err != nil {
			slog.Warn("crawler: index failed", "path", path, "error", err)
		}

	case event.Has(fsnotify.Write):
		if !SupportedExt(ext) {
			return
		}
		slog.Info("crawler: re-indexing modified file", "path", path)
		if err := w.indexFile(ctx, path); err != nil {
			slog.Warn("crawler: re-index failed", "path", path, "error", err)
		}

	case event.Has(fsnotify.Remove), event.Has(fsnotify.Rename):
		w.forgetDirs(path)
		absPath, _ := filepath.Abs(path)
		if !SupportedExt(ext) {
			// A removed or moved directory arrives as one event for the
			// directory itself, so drop everything indexed beneath it. For a
			// path that was never a directory the prefix matches nothing.
			if pr, ok := w.indexer.(PrefixRemover); ok {
				n, err := pr.RemoveByIDPrefix(ctx, absPath+string(filepath.Separator))
				if err != nil {
					slog.Warn("crawler: removing a deleted directory from the index failed", "path", path, "error", err)
				} else if n > 0 {
					w.logger.Log("REMOVED", absPath)
				}
			}
			return
		}
		slog.Info("crawler: removing deleted file from index", "path", path)
		if err := w.removeFile(ctx, absPath, ext); err != nil {
			slog.Warn("crawler: remove failed", "path", path, "error", err)
		} else {
			w.logger.Log("REMOVED", absPath)
		}
	}
}

// removeFile removes a deleted/renamed-away file's indexed content. For a
// plain-text file (added as a single document at id == absPath) that is an
// ordinary Remove. For a chunked file (ext has a registered FileIndexer) the
// actual document IDs are "<absPath>#p...#c...", so a plain Remove(absPath)
// would be a silent no-op — it removes by prefix instead, when the indexer
// supports it (see PrefixRemover).
func (w *Watcher) removeFile(ctx context.Context, absPath, ext string) error {
	if _, chunked := w.fileIndexers[ext]; chunked {
		if pr, ok := w.indexer.(PrefixRemover); ok {
			_, err := pr.RemoveByIDPrefix(ctx, chunkIDPrefix(absPath))
			return err
		}
	}
	return w.indexer.Remove(ctx, absPath)
}

func (w *Watcher) indexFile(ctx context.Context, path string) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}

	// Content-hash deduplication gate: skip if file is unchanged since last index.
	if w.skipFile != nil && w.skipFile(absPath) {
		slog.Debug("crawler: skipping unchanged file", "path", absPath)
		return nil
	}

	ext := strings.ToLower(filepath.Ext(path))
	if fi, ok := w.fileIndexers[ext]; ok {
		// Re-indexing (file modified) can produce fewer chunks than the
		// previous version had; clear the old ones first so a shrunk file
		// doesn't leave stale chunks from its earlier, longer content behind.
		// One that replaces a file in a single step is not cleared first: a
		// failure between the two would leave the file unsearchable.
		atomic, _ := fi.(interface{ ReplacesAtomically() bool })
		if pr, ok := w.indexer.(PrefixRemover); ok && (atomic == nil || !atomic.ReplacesAtomically()) {
			if _, err := pr.RemoveByIDPrefix(ctx, chunkIDPrefix(absPath)); err != nil {
				// Indexing on top of chunks we could not clear would mix two versions of the file.
				slog.Warn("crawler: clearing old chunks before re-index failed, leaving the file as it was", "path", absPath, "error", err)
				if w.onFileError != nil {
					w.onFileError(absPath, err)
				}
				return nil
			}
		}
		_, ferr := fi.Index(ctx, absPath, absPath)
		if ferr != nil {
			slog.Warn("crawler: rich-format index failed, skipping", "path", path, "error", ferr)
			if w.onFileError != nil {
				w.onFileError(absPath, ferr)
			}
			return nil
		}
		if w.onFileIndexed != nil {
			w.onFileIndexed(absPath)
		}
		w.logger.Log("INDEXED", absPath)
		if w.afterFile != nil {
			w.afterFile(absPath)
		}
		return nil
	}

	// The file exists but can no longer be indexed (it was emptied, or became
	// unreadable). Nothing else will notice, so drop the text its earlier
	// version left behind rather than keep serving it.
	failed := func(err error) error {
		if rerr := w.indexer.Remove(ctx, absPath); rerr != nil {
			slog.Warn("crawler: could not drop the stale document of an unindexable file", "path", absPath, "error", rerr)
		}
		if w.onFileError != nil {
			w.onFileError(absPath, err)
			return nil
		}
		return err
	}
	text, err := ExtractText(path)
	if err != nil {
		return failed(err)
	}
	if err := w.indexer.Add(ctx, absPath, text); err != nil {
		return failed(err)
	}
	w.logger.Log("INDEXED", absPath)
	if w.afterFile != nil {
		w.afterFile(absPath)
	}
	return nil
}
