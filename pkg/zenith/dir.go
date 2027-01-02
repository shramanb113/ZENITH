package zenith

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/files"
	"github.com/shramanb113/ZENITH/internal/ingest/reconcile"
	"github.com/shramanb113/ZENITH/internal/ingest/sharedfile"
)

// DirReport says what AddDir did, counting files.
type DirReport struct {
	Added, Updated, Unchanged, Removed int
	// Failed holds the files that could not be indexed, as "path: reason".
	Failed []string
	// Skipped holds what was left out, as "path: reason". A hidden, dependency
	// or ignored folder is listed once, not file by file.
	Skipped []string
	// Dir is where AddURL keeps its copy of the source; AddDir leaves it empty.
	Dir string
}

// dirStamp is the passage attribute AddDir recognises its own files by.
const dirStamp = "_filehash"

// rootStamp is the passage attribute naming the folder or file that was asked
// to be indexed. A later run on a folder above it keeps what it holds, even
// where that run leaves the files out.
const rootStamp = "_root"

// FileRoot records the folder that was asked to be indexed when the file was
// added; see IndexedRoot.
func FileRoot(root string) FileOption { return func(o *fileOptions) { o.root = root } }

// IndexedRoot returns the folder or file recorded with FileRoot or AddDir for
// the passage id, or "".
func (db *DB) IndexedRoot(id string) string {
	a, err := db.GetAttrs(id)
	if err != nil {
		return ""
	}
	root, _ := a[rootStamp].(string)
	return root
}

// AddDir adds every text file and PDF under dir with AddFile, each under its
// absolute path. Running it again adds what is new, replaces what changed and
// removes what was deleted. Hidden files and folders, dependency and build
// folders, what a .gitignore under dir excludes, symbolic links, images and
// files without text are skipped and listed in the report.
//
// FileAttrs applies to every file, FileMaxNew to the whole folder; FileID and
// FileSource are refused. A file that fails is listed in the report and does
// not stop the others; ErrIndexFull and a cancelled ctx do stop.
func (db *DB) AddDir(ctx context.Context, dir string, opts ...FileOption) (rep DirReport, err error) {
	if db == nil {
		return rep, errors.New("zenith: AddDir called on nil DB")
	}
	var o fileOptions
	for _, fn := range opts {
		fn(&o)
	}
	if o.id != "" || o.source != "" {
		return rep, fmt.Errorf("zenith: %w: FileID and FileSource name one file", ErrInvalidOption)
	}
	if o.ref != "" || o.cacheDir != "" {
		return rep, fmt.Errorf("zenith: %w: FileRef and FileCacheDir apply to AddURL", ErrInvalidOption)
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return rep, prefixed(err)
	}
	// Ids are paths: one folder spelled two ways must not be two sets of ids.
	root = crawler.TrueCase(root)
	if info, err := os.Stat(root); err != nil {
		return rep, prefixed(err)
	} else if !info.IsDir() {
		return rep, fmt.Errorf("zenith: %w: %s is not a folder", ErrInvalidOption, dir)
	}
	attrs, err := json.Marshal(o.attrs)
	if err != nil {
		return rep, fmt.Errorf("zenith: %w: %v", ErrInvalidAttrs, err)
	}

	left := -1 // passages that may still be added; -1 is no limit
	if o.maxNew != nil {
		left = *o.maxNew
	}
	// One look at what is stored, not one for each file: the passages of every
	// file under root, and the stamp of those AddDir added.
	under := strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	stored, stamps := map[string]int{}, map[string]string{}
	roots := map[string]string{}
	for _, id := range db.IDs(under) {
		a, err := db.GetAttrs(id)
		if err != nil {
			continue
		}
		source, _ := a["source"].(string)
		if source == "" {
			continue
		}
		stored[source]++
		if s, ok := a[dirStamp].(string); ok {
			stamps[source] = s
			roots[source], _ = a[rootStamp].(string)
		}
	}

	workers, ordered := db.dirWorkers()
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex // rep's counts and lists, and fatal
		fatal error      // the first error that stops the whole folder
		slots = make(chan struct{}, workers)
		// Parsing a PDF holds much memory, so only a few are read at once.
		heavy   = make(chan struct{}, min(workers, heavyFiles))
		limited = left >= 0 // left itself is read and written under db.mu
	)
	actx, stop := context.WithCancel(ctx)
	defer stop()
	onProgress, _ := ctx.Value(progressKey{}).(func(done, total int))
	last := make(chan struct{}) // closed when the file before has finished
	close(last)
	if fn := onProgress; fn != nil && workers > 1 && !ordered {
		var one sync.Mutex
		actx = ContextWithProgress(actx, func(done, total int) {
			one.Lock()
			defer one.Unlock()
			fn(done, total)
		})
	}
	stopped := func() error { mu.Lock(); defer mu.Unlock(); return fatal }
	seen := map[string]bool{}
	ignore := crawler.NewIgnorer(root)
	skip := func(path, why string) {
		mu.Lock()
		defer mu.Unlock()
		rep.Skipped = append(rep.Skipped, path+": "+why)
	}
	fail := func(path string, err error) {
		mu.Lock()
		defer mu.Unlock()
		rep.Failed = append(rep.Failed, path+": "+err.Error())
	}
	var unread []string // what could not be looked at is not deleted
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, werr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if werr != nil {
			fail(path, werr)
			unread = append(unread, path)
			return nil
		}
		if path != root && ignore.Skip(path, d.IsDir()) {
			skip(path, "hidden, ignored or a dependency or build folder")
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		switch {
		case !d.Type().IsRegular():
			skip(path, "not a regular file")
			return nil
		case files.IsImageExt(ext):
			skip(path, "image")
			return nil
		case !files.Supports(ext):
			skip(path, "unsupported file type")
			return nil
		}
		seen[path] = true
		stamp, err := stampOf(path, attrs)
		if err != nil {
			fail(path, err)
			return nil
		}
		known := stored[path] > 0
		if known && stamps[path] == stamp && (sentencesDeferred(ctx) || !db.LacksSentenceVectors(path)) {
			rep.Unchanged++
			return nil
		}
		prev := stored[path]
		add := append(slices.Clone(opts), func(f *fileOptions) {
			f.stamp, f.root, f.maxNew = stamp, root, nil
			if limited {
				f.maxNew = &left
				f.onStore = func(n int) { left = max(left-max(n-prev, 0), 0) }
			}
		})
		var t *turn
		fctx := actx
		if ordered {
			t = &turn{ctx: actx, prev: last, done: make(chan struct{})}
			last = t.done
			add = append(add, t.hold)
			if onProgress != nil {
				fctx = ContextWithProgress(actx, t.progress(onProgress))
			}
		}
		slots <- struct{}{}
		if err := stopped(); err != nil {
			<-slots
			return err
		}
		if ext == ".pdf" {
			heavy <- struct{}{}
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if ext == ".pdf" {
				defer func() { <-heavy }()
			}
			if t != nil {
				defer t.end() // after the outcome is recorded
			}
			n, err := db.AddFile(fctx, path, add...)
			if t != nil {
				// Callbacks AddFile left held run here, outside its recover.
				func() {
					defer func() {
						if r := recover(); r != nil {
							err = db.poisoned(r)
						}
					}()
					t.wait()
				}()
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, ErrIndexFull), errors.Is(err, ErrClosed), errors.Is(err, ErrReadOnly):
				if fatal == nil {
					fatal = err
					stop()
				}
			case err != nil && actx.Err() != nil: // cancelled, not a bad file
			case errors.Is(err, crawler.ErrNotIndexable): // holds no text
				// AddFile has removed the old version of a text file that is now
				// empty. A PDF or page that yielded nothing may just not have been
				// read, so its old version stays.
				if known && ext != ".pdf" && ext != ".html" && ext != ".htm" {
					rep.Removed++
				}
				rep.Skipped = append(rep.Skipped, path+": no text found (an empty file, or a scanned PDF)")
			case err != nil:
				rep.Failed = append(rep.Failed, path+": "+err.Error())
			case n == 0:
				rep.Skipped = append(rep.Skipped, path+": no text found (an empty file, or a scanned PDF)")
			case known:
				rep.Updated++
			default:
				rep.Added++
			}
		}()
		return nil
	})
	wg.Wait()
	slices.Sort(rep.Skipped)
	slices.Sort(rep.Failed)
	if fatal != nil {
		return rep, fatal
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return rep, err
	}

	// Remove what an earlier run added and is no longer there.
	for source := range stamps {
		if seen[source] || slices.ContainsFunc(unread, func(u string) bool {
			return source == u || strings.HasPrefix(source, u+string(filepath.Separator))
		}) {
			continue
		}
		// A folder below this one, indexed on purpose, keeps its files.
		if r := roots[source]; strings.HasPrefix(r, under) {
			if _, err := os.Stat(source); err == nil {
				continue
			}
		}
		if _, err := db.RemoveFile(ctx, source); err != nil {
			return rep, err
		}
		rep.Removed++
	}
	// Where names ignore case, earlier releases could index one file under two
	// spellings of its path.
	copies, err := reconcile.Respelled(ctx, db, root, func(id string) (map[string]any, string) {
		a, _ := db.GetAttrs(id)
		text, _, _ := db.Get(id)
		return a, text
	}, false)
	if err != nil {
		return rep, err
	}
	rep.Removed += len(copies.GoneSources)
	return rep, nil
}

// dirWorkers is how many files AddDir adds at once, and whether they must take
// effect one at a time in the order of the walk.
//
// A model that gathers the passages of several files into one request or GPU
// batch gets many files, which are stored as they arrive. The built-in model
// gets a few, stored in order, so that the index, what a full one holds and what
// callbacks are told are the same as adding them one by one. Anything else gets
// one: a caller's own embedder need not expect more.
func (db *DB) dirWorkers() (workers int, ordered bool) {
	switch {
	case db.remote || db.workers > 0:
		return db.IndexWorkers(), false
	case db.semantic && db.opts.embedder == nil:
		return db.IndexWorkers(), true
	}
	return 1, false
}

// turn is the place of one file among those being added at once. The file is
// read and embedded straight away; it is stored, and its callbacks are run,
// once every file before it has finished.
type turn struct {
	ctx        context.Context // done once no further file is to be added
	prev, done chan struct{}
	held       []func() // callbacks made before the turn came
}

// wait returns when the turn has come, having run the held callbacks. Only the
// file's own goroutine calls it, report and end.
func (t *turn) wait() {
	<-t.prev
	// Taken first, so that a callback that panics is not run a second time.
	held := t.held
	t.held = nil
	for _, f := range held {
		t.run(f)
	}
}

// run calls f, unless the folder stopped before this file: added one by one, it
// would not have been read.
func (t *turn) run(f func()) {
	if t.ctx.Err() == nil {
		f()
	}
}

// report runs f now if the turn has come, and holds it otherwise.
func (t *turn) report(f func()) {
	select {
	case <-t.prev:
		t.wait()
		t.run(f)
	default:
		t.held = append(t.held, f)
	}
}

// end lets the next file take its turn.
func (t *turn) end() {
	t.wait()
	close(t.done)
}

func (t *turn) progress(fn func(done, total int)) func(done, total int) {
	return func(done, total int) { t.report(func() { fn(done, total) }) }
}

// hold makes AddFile keep to the turn. It goes after the caller's options,
// whose callbacks it wraps.
func (t *turn) hold(o *fileOptions) {
	o.turn = t.wait
	if fn := o.progress; fn != nil {
		o.progress = t.progress(fn)
	}
	if fn := o.warn; fn != nil {
		o.warn = func(err error) { t.report(func() { fn(err) }) }
	}
}

// heavyFiles is the most PDFs AddDir reads at once.
const heavyFiles = 4

// stampOf identifies a file's content together with the attributes it is added with.
func stampOf(path string, attrs []byte) (string, error) {
	f, err := sharedfile.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	h.Write([]byte{0})
	h.Write(attrs)
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}
