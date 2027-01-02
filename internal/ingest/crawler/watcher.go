package crawler

import (
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/serve/activitylog"

	"github.com/shramanb113/ZENITH/internal/panics"
)

const indexWorkers = 4 // concurrent workers for IndexDir

// heavyExt are the formats read by parsing or OCR, which hold much memory and
// CPU each: no more than indexWorkers of them run at once.
var heavyExt = map[string]bool{".pdf": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".bmp": true, ".tif": true, ".tiff": true, ".webp": true}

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

// Sweeper is implemented by indexers that can drop the documents under dir
// whose files are gone, returning those files. The Watcher uses it after
// fsnotify has lost events.
type Sweeper interface {
	Sweep(ctx context.Context, dir string) (gone []string, err error)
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
	afterRemove   func(absPath string)
	onFileError   func(path string, err error) // called for a file that failed to index
	watcher       *fsnotify.Watcher
	logger        *activitylog.Logger
	mu            sync.Mutex
	watching      map[string]struct{}
	subtrees      map[string]struct{} // those of watching that cover their whole tree
	warnOnce      sync.Once
	roots         []string                     // what Watch was asked to watch
	walked        map[string]struct{}          // see seen.go
	seen          map[string][sha256.Size]byte // see seen.go
	failedRemote  map[string]struct{}          // see retry.go
	retryMin      time.Duration
	retryMax      time.Duration
	workers       int           // files in flight in IndexDir
	heavy         chan struct{} // slots for heavyExt files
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
		subtrees:     make(map[string]struct{}),
		walked:       make(map[string]struct{}),
		seen:         make(map[string][sha256.Size]byte),
		failedRemote: make(map[string]struct{}),
		retryMin:     defaultRetryMin,
		retryMax:     defaultRetryMax,
		workers:      indexWorkers,
		heavy:        make(chan struct{}, indexWorkers),
	}, nil
}

// IndexDir performs a one-time, recursive walk of dir, indexing every supported
// file. It uses a worker pool of indexWorkers goroutines so that I/O-heavy
// operations (Nerve gRPC calls for PDFs/images) overlap rather than serialise.
// Engine write operations are still serial — the lock inside AddBatch/Add
// handles concurrency safely.
func (w *Watcher) IndexDir(ctx context.Context, dir string) error {
	return w.indexDir(ctx, dir, false)
}

// indexDir is IndexDir; with remember set, the folders and files it covers are
// noted so that their queued events do not index them again.
func (w *Watcher) indexDir(ctx context.Context, dir string, remember bool) error {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = TrueCase(abs)
	}
	// Collect all supported files first, then dispatch in parallel.
	var files []string
	ignore := NewIgnorer(dir)
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			slog.Warn("crawler: walk error", "path", path, "error", err)
			return nil
		}
		if path != dir && ignore.Skip(path, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if remember {
				w.noteWalked(path) // before its entries are read
			}
			awaitUnlocked(ctx, path) // WalkDir reads them next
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

	workers := min(w.workers, len(files))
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
				if ctx.Err() != nil {
					return
				}
				if remember {
					results <- result{w.indexWalked(ctx, path)}
					continue
				}
				_, err := w.indexHeld(ctx, path)
				results <- result{err}
			}
		}()
	}

	wg.Wait()
	close(results)
	if err := ctx.Err(); err != nil {
		return err
	}

	for r := range results {
		if r.err != nil {
			return r.err
		}
	}
	return nil
}

// SetWorkers sets how many files IndexDir has in flight. Raise it for a model
// reached over the network, which answers many files' texts in one request.
func (w *Watcher) SetWorkers(n int) {
	if n > 0 {
		w.workers = n
	}
}

// indexHeld is indexFile, holding one of the heavy slots for a heavy format.
func (w *Watcher) indexHeld(ctx context.Context, path string) (bool, error) {
	if heavyExt[strings.ToLower(filepath.Ext(path))] {
		select {
		case w.heavy <- struct{}{}:
			defer func() { <-w.heavy }()
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return w.indexFile(ctx, path)
}

// Watch starts watching dir (and all subdirectories discovered during the
// initial walk) for file-system changes. It blocks until ctx is cancelled.
func (w *Watcher) Watch(ctx context.Context, dir string) error {
	return w.WatchMultiple(ctx, []string{dir})
}

// WatchMultiple registers all dirs with the fsnotify watcher, then runs a
// single shared event loop until ctx is cancelled. Use this instead of
// calling Watch concurrently when you want to watch several directories.
func (w *Watcher) WatchMultiple(ctx context.Context, dirs []string) error {
	// Before the first watch: adding a later one can wait on the events of an
	// earlier one being taken.
	notices := w.pump()
	for _, dir := range dirs {
		// Event paths are built from the watched one, and the bookkeeping
		// compares them with absolute paths.
		dir, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		dir = TrueCase(dir)
		if err := w.watchTree(dir); err != nil {
			return err
		}
		w.mu.Lock()
		w.roots = append(w.roots, dir)
		w.mu.Unlock()
		slog.Info("crawler: watching directory", "dir", dir)
	}

	var retry <-chan time.Time // nil, so never ready, while nothing failed
	delay := w.retryMin
	for {
		if retry == nil && w.anyFailed() {
			retry = time.After(delay)
		}
		select {
		case <-ctx.Done():
			return w.watcher.Close()
		case <-retry:
			retry = nil
			if w.retryFailed(ctx) {
				delay = w.retryMin
			} else {
				delay = min(2*delay, w.retryMax)
			}
		case n, ok := <-notices:
			if !ok {
				return nil
			}
			if n.err != nil {
				w.handleError(ctx, n.err)
			} else {
				w.handleEvent(ctx, n.event)
			}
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

// SetAfterRemove registers a callback invoked when the watcher drops what is
// indexed for a path, a file or a directory. Use it to forget content-hash
// records, so that the same content coming back is indexed again.
func (w *Watcher) SetAfterRemove(fn func(absPath string)) {
	w.afterRemove = fn
}

// ─── Internal ──────────────────────────────────────────────────────────────────

func (w *Watcher) handleEvent(ctx context.Context, event fsnotify.Event) {
	path := event.Name
	ext := strings.ToLower(filepath.Ext(path))

	if event.Has(fsnotify.Create|fsnotify.Write) && w.skippedBelow(path) {
		return
	}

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
			if err := w.watchTree(path); err != nil {
				slog.Warn("crawler: watching a new directory failed", "path", path, "error", err)
			}
			if w.walkedAlready(path) {
				return
			}
			if err := w.indexDir(ctx, path, true); err != nil {
				slog.Warn("crawler: indexing a new directory failed", "path", path, "error", err)
			}
			return
		}
		if !SupportedExt(ext) {
			return
		}
		slog.Info("crawler: indexing new file", "path", path)
		if err := w.indexChanged(ctx, path); err != nil {
			slog.Warn("crawler: index failed", "path", path, "error", err)
		}

	case event.Has(fsnotify.Write):
		if !SupportedExt(ext) {
			return
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return // a folder's own modification says nothing about a file
		}
		slog.Info("crawler: re-indexing modified file", "path", path)
		if err := w.indexChanged(ctx, path); err != nil {
			slog.Warn("crawler: re-index failed", "path", path, "error", err)
		}

	case event.Has(fsnotify.Remove), event.Has(fsnotify.Rename):
		w.forgetDirs(path)
		absPath, _ := filepath.Abs(path)
		// Runs after removed, below: the name may be taken again already.
		defer w.replaced(ctx, absPath)
		defer w.removed(absPath)
		// A removed or moved directory arrives as one event for the directory
		// itself, which does not say it was one, and a directory can be named
		// like a file ("chart.js"). So always drop what is indexed beneath the
		// path; for a file the prefix matches nothing.
		if pr, ok := w.indexer.(PrefixRemover); ok {
			n, err := pr.RemoveByIDPrefix(ctx, absPath+string(filepath.Separator))
			if err != nil {
				slog.Warn("crawler: removing a deleted directory from the index failed", "path", path, "error", err)
			} else if n > 0 {
				w.logger.Log("REMOVED", absPath)
			}
		}
		if !SupportedExt(ext) {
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

// replaced handles a removed or renamed path that exists again as if it had
// been created. Its own Create event cannot be relied on: on macOS fsnotify
// reads the parent directory, and if it does so before it has seen the old
// entry go, it takes the new one for the old and stays silent.
func (w *Watcher) replaced(ctx context.Context, path string) {
	// The exact spelling: a case-only rename leaves the old one openable where
	// names ignore case.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == filepath.Base(path) }) {
		return
	}
	w.handleEvent(ctx, fsnotify.Event{Name: path, Op: fsnotify.Create})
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

// indexFile indexes one file. indexed is false when it was skipped or failed;
// a failure that was reported through onFileError returns no error.
func (w *Watcher) indexFile(ctx context.Context, path string) (indexed bool, err error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}
	// A parser or indexer that panics fails this file, not the watcher.
	defer panics.Recover("crawler: indexing "+path, func(perr error) {
		indexed, err = false, perr
		if w.onFileError != nil {
			// The callback may be what panicked: it must not do so a second time.
			defer panics.Recover("crawler: reporting "+path, nil)
			w.onFileError(absPath, perr)
			err = nil
		}
	})
	awaitUnlocked(ctx, absPath) // skipFile and the extractors read it

	// Content-hash deduplication gate: skip if file is unchanged since last index.
	if w.skipFile != nil && w.skipFile(absPath) {
		slog.Debug("crawler: skipping unchanged file", "path", absPath)
		return false, nil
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
				return false, nil
			}
		}
		_, ferr := fi.Index(ctx, absPath, absPath)
		w.noteResult(absPath, ferr)
		if ferr != nil {
			if w.onFileError != nil {
				w.onFileError(absPath, ferr) // the caller reports it; once is enough
			} else {
				slog.Warn("crawler: rich-format index failed, skipping", "path", path, "error", ferr)
			}
			w.removed(absPath) // its passages may be gone: nothing may vouch for it
			return false, nil
		}
		if w.onFileIndexed != nil {
			w.onFileIndexed(absPath)
		}
		w.logger.Log("INDEXED", absPath)
		if w.afterFile != nil {
			w.afterFile(absPath)
		}
		return true, nil
	}

	// The file exists but can no longer be indexed (it was emptied, or became
	// unreadable). Nothing else will notice, so drop the text its earlier
	// version left behind rather than keep serving it.
	failed := func(err error) (bool, error) {
		if rerr := w.indexer.Remove(ctx, absPath); rerr != nil {
			slog.Warn("crawler: could not drop the stale document of an unindexable file", "path", absPath, "error", rerr)
		}
		w.removed(absPath)
		if w.onFileError != nil {
			w.onFileError(absPath, err)
			return false, nil
		}
		return false, err
	}
	text, err := ExtractText(path)
	if err != nil {
		return failed(err)
	}
	if err := w.indexer.Add(ctx, absPath, text); err != nil {
		w.noteResult(absPath, err)
		if !errors.Is(err, embedding.ErrRemote) {
			return failed(err)
		}
		// The file is fine and the model is not answering: keep the version
		// already indexed until a retry replaces it.
		w.removed(absPath)
		if w.onFileError != nil {
			w.onFileError(absPath, err)
			return false, nil
		}
		return false, err
	}
	w.noteResult(absPath, nil)
	w.logger.Log("INDEXED", absPath)
	if w.afterFile != nil {
		w.afterFile(absPath)
	}
	return true, nil
}
