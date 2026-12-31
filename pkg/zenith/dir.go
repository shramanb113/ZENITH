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
)

// DirReport says what AddDir did, counting files.
type DirReport struct {
	Added, Updated, Unchanged, Removed int
	// Failed holds the files that could not be indexed, as "path: reason".
	Failed []string
	// Skipped holds what was left out, as "path: reason". A hidden, dependency
	// or ignored folder is listed once, not file by file.
	Skipped []string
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

	// A model that gathers the passages of several files into one request or
	// GPU batch gets several files at once; otherwise they go one by one.
	workers := 1
	if db.remote || db.workers > 0 {
		workers = db.IndexWorkers()
	}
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
	if fn, ok := ctx.Value(progressKey{}).(func(done, total int)); ok && workers > 1 {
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
			n, err := db.AddFile(actx, path, add...)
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

// heavyFiles is the most PDFs AddDir reads at once.
const heavyFiles = 4

// stampOf identifies a file's content together with the attributes it is added with.
func stampOf(path string, attrs []byte) (string, error) {
	f, err := os.Open(path)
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
