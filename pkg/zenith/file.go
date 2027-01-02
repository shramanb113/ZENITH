package zenith

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/ingest/chunk"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/files"
)

// FileOption customises AddFile.
type FileOption func(*fileOptions)

type fileOptions struct {
	id      string
	source  string
	attrs   Attrs
	warn    func(error)
	maxNew  *int
	onStore func(passages int) // told what a limited add is about to take
	stamp   string             // set by AddDir
	root    string             // see FileRoot
	turn    func()             // set by AddDir: returns when the file may be stored
	// replaceDoc also drops a document stored under the file's id itself.
	replaceDoc bool
	progress   func(done, total int)
	ref        string // see FileRef
	cacheDir   string // see FileCacheDir
}

// FileID names the file inside the index. The default is its absolute path.
// Its passages are stored as "<id>#p<page>#c<n>" (PDF) or "<id>#c<n>" (other
// files), so RemoveByPrefix(id + "#") removes the whole file.
func FileID(id string) FileOption { return func(o *fileOptions) { o.id = id } }

// FileReplacesDocument also removes, in the same step, a document that was
// added under the file's id with Add, as earlier releases stored text files.
func FileReplacesDocument() FileOption { return func(o *fileOptions) { o.replaceDoc = true } }

// FileOnProgress is told how many of the file's passages are embedded so far,
// for a file large enough to take a while. It is called from the goroutine that
// adds the file. Cancel the context to stop; nothing of the file is then stored.
func FileOnProgress(fn func(done, total int)) FileOption {
	return func(o *fileOptions) { o.progress = fn }
}

// FileSource sets the "source" attribute of the file's passages, which is its
// path by default: use it when the path is a temporary copy of an upload. It
// also gives the id when FileID is absent.
func FileSource(name string) FileOption { return func(o *fileOptions) { o.source = name } }

// FileOnWarning is told about a problem that did not stop the file from being
// added, such as an image whose text could not be read.
func FileOnWarning(fn func(error)) FileOption { return func(o *fileOptions) { o.warn = fn } }

// FileMaxNew refuses the file with ErrIndexFull when adding it would grow the
// index by more than n passages. Replacing a file counts only the difference.
func FileMaxNew(n int) FileOption { return func(o *fileOptions) { o.maxNew = &n } }

// FileAttrs attaches attributes to every passage of the file. AddFile also sets
// "source" (the file's path) and, for a PDF, "page"; those two cannot be overridden.
func FileAttrs(a Attrs) FileOption { return func(o *fileOptions) { o.attrs = a } }

// AddFile reads a PDF, text file or image, cuts it into passages the
// embedding model can read whole and adds them, so a search finds the passage
// (and its page or lines) instead of one huge document. It returns how many
// passages it added.
//
// Adding a file that is already in the index replaces it in one step: a crash
// leaves the old version or the new one, never a mix.
//
// A file that yields no text is an error (crawler.ErrNotIndexable). For a text
// file known to hold none (empty, or not indexable as text: binary, over 32 MB,
// or UTF-16) the earlier version is removed. A PDF, image or HTML file that
// yields nothing may just not have been read, so the earlier version stays; use
// RemoveFile to drop it.
func (db *DB) AddFile(ctx context.Context, path string, opts ...FileOption) (n int, err error) {
	if db == nil {
		return 0, errors.New("zenith: AddFile called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			err = db.poisoned(r)
		}
	}()
	if strings.TrimSpace(path) == "" {
		return 0, fmt.Errorf("zenith: %w: file path is empty", ErrInvalidOption)
	}
	abs, aerr := filepath.Abs(path)
	if aerr != nil {
		abs = path
	}
	var o fileOptions
	for _, fn := range opts {
		fn(&o)
	}
	name := o.source // what an image with no readable text is indexed by
	if o.source == "" {
		o.source = abs
		if o.id == "" {
			o.id = abs
		}
	} else if o.id == "" {
		o.id = o.source
	}
	if strings.TrimSpace(o.id) == "" {
		return 0, fmt.Errorf("zenith: %w: FileID must be non-empty", ErrInvalidID)
	}
	if err := validateID(o.id); err != nil {
		return 0, err
	}
	if chunkid.ReadsAsPage(o.id) {
		return 0, fmt.Errorf("zenith: %w: FileID %q reads as a page of another file", ErrInvalidID, o.id)
	}

	ext := strings.ToLower(filepath.Ext(abs))
	if !files.Supports(ext) {
		ext = ".txt" // any other file that turns out to be text
	}
	passages, ocrErr, err := files.ExtractWithOCRStatus(abs, ext, o.id, name, db.fileSplitter())
	if errors.Is(err, crawler.ErrNotIndexable) {
		if o.turn != nil {
			o.turn()
			if cerr := ctx.Err(); cerr != nil {
				return 0, prefixed(cerr)
			}
		}
		if derr := db.dropFile(ctx, o.id, o.source); derr != nil {
			return 0, derr
		}
		return 0, fmt.Errorf("zenith: %s: %w", filepath.Base(abs), err)
	}
	if err != nil {
		return 0, fmt.Errorf("zenith: %s: %w: %w", filepath.Base(abs), ErrUnreadableFile, err)
	}
	if ocrErr != nil && o.warn != nil {
		o.warn(ocrErr)
	}
	if len(passages) == 0 {
		return 0, fmt.Errorf("zenith: %s: %w", filepath.Base(abs), crawler.ErrNotIndexable)
	}

	batch := make([]index.BatchDoc, len(passages))
	embeds := make(map[string]string, len(passages))
	keep := make(map[string]bool, len(passages))
	for i, p := range passages {
		if err := validateID(p.ID); err != nil {
			return 0, err
		}
		if err := validateText(p.Text); err != nil {
			return 0, err
		}
		a := Attrs{}
		for k, v := range o.attrs {
			a[k] = v
		}
		for k, v := range p.Attrs {
			a[k] = v
		}
		a["source"] = o.source
		if o.stamp != "" {
			a[dirStamp] = o.stamp
		}
		if o.root != "" {
			a[rootStamp] = o.root
		} else if r := db.IndexedRoot(p.ID); r != "" {
			a[rootStamp] = r // re-added by something that does not know it
		}
		ia, err := toIndexAttrs(a)
		if err != nil {
			return 0, prefixed(err)
		}
		batch[i] = index.BatchDoc{ID: p.ID, Text: sanitiseText(p.Text), Attrs: ia}
		embeds[p.ID] = sanitiseText(p.Embed)
		keep[p.ID] = true
	}
	slices.SortFunc(batch, func(a, b index.BatchDoc) int { return strings.Compare(a.ID, b.ID) })

	err = db.commit(ctx, batch, commitOptions{atomic: true, embeds: embeds, progress: o.progress, turn: o.turn, drop: func() ([]string, error) {
		stale := db.staleLocked(o.id, o.source, keep)
		// The filename document of an unreadable image is staleLocked's.
		if o.replaceDoc && !keep[o.id] && db.engine.GetAttrs(o.id)["_source"].S != "filename" {
			stale = append(stale, db.storedIDs(o.id)...)
			slices.Sort(stale)
			stale = slices.Compact(stale)
		}
		if o.maxNew == nil {
			return stale, nil
		}
		grow := -len(documentIDs(stale, ""))
		for id := range keep {
			if len(db.storedIDs(id)) == 0 {
				grow++
			}
		}
		if grow > *o.maxNew {
			return nil, ErrIndexFull
		}
		if o.onStore != nil {
			o.onStore(len(batch)) // under db.mu, where the limit was just checked
		}
		return stale, nil
	}})
	if err != nil {
		return 0, err
	}
	return len(batch), nil
}

// RemoveFile removes what is stored for the file id, as one atomic batch: the
// passages AddFile cut from it and the document under id itself. Other
// documents whose ids start with id+"#" stay. It returns how many documents it
// removed.
func (db *DB) RemoveFile(ctx context.Context, id string) (n int, err error) {
	if db == nil {
		return 0, errors.New("zenith: RemoveFile called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			db.closed.Store(true)
			n, err = 0, fmt.Errorf("zenith: internal error: %v", r)
		}
	}()
	if _, part := isPart(id); id == "" || part {
		return 0, ErrInvalidID
	}

	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed.Load() {
		return 0, db.errClosed()
	}
	if db.opts.readOnly {
		return 0, ErrReadOnly
	}
	stored := append(db.staleLocked(id, id, nil), db.storedIDs(id)...)
	if len(stored) == 0 {
		return 0, nil
	}
	slices.Sort(stored)
	stored = slices.Compact(stored)
	if err := db.removeLocked(ctx, stored); err != nil {
		return 0, err
	}
	return len(documentIDs(stored, "")), nil
}

// deletionIDs lists what deleting the document id removes: what is stored under
// it, the passages AddFile cut from a file of that id, or else id itself.
// Caller holds db.mu exclusively.
func (db *DB) deletionIDs(id string) []string {
	ids := append(db.staleLocked(id, id, nil), db.storedIDs(id)...)
	if len(ids) == 0 {
		return []string{id}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// dropFile removes what AddFile stored for a file that no longer holds anything.
func (db *DB) dropFile(ctx context.Context, id, source string) error {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed.Load() {
		return db.errClosed()
	}
	stale := db.staleLocked(id, source, nil)
	if len(stale) == 0 {
		return nil
	}
	if db.opts.readOnly {
		return ErrReadOnly
	}
	return db.removeLocked(ctx, stale)
}

// staleLocked lists what is stored for an earlier version of the file id and
// is not being written again. Only passages that ZENITH cut from a file count:
// a caller's own "id#..." documents stay. source is what this file is being
// indexed as. Caller holds db.mu exclusively.
func (db *DB) staleLocked(id, source string, keep map[string]bool) []string {
	var stale []string
	owned := db.ownedLocked(id)
	for doc := range owned {
		if keep[doc] {
			continue
		}
		stored := db.storedIDs(doc)
		if len(stored) == 0 {
			delete(owned, doc) // deleted since it was recorded
			continue
		}
		attrs := db.engine.GetAttrs(doc)
		if _, whole := db.engine.GetText(doc); !whole {
			attrs = db.engine.GetAttrs(chunkid.Part(doc, 0))
		}
		if cutByAddFile(attrs, source) {
			stale = append(stale, stored...)
		}
	}
	// An image with no readable text is stored under the file's id itself.
	if !keep[id] && db.engine.GetAttrs(id)["_source"].S == "filename" {
		stale = append(stale, id)
	}
	slices.Sort(stale)
	return stale
}

// cutByAddFile reports whether attrs are those of a passage cut from a file.
// "source" alone is not enough, as callers use that name themselves; passages
// stored before positions were recorded carry the file's own path there.
func cutByAddFile(attrs index.Attrs, source string) bool {
	for _, name := range []string{"_start", "_chunk", "_page", "_image", "_source"} {
		if _, has := attrs[name]; has {
			return true
		}
	}
	at, has := attrs["source"]
	return has && at.S == source
}

// fileSplitter cuts files to the size the embedding model reads.
func (db *DB) fileSplitter() files.Splitter {
	max, window := db.opts.chunking.MaxTokens, 0
	var count chunk.Counter
	if db.counter != nil {
		window, count = db.counter.TokenBudget(), db.counter.CountTokens
	}
	if max == 0 {
		max = defaultPartSize(window) // no model: window is 0, so 200
	}
	if window > 0 {
		max = min(max, window)
	}
	return func(text string, lang chunk.Lang, path string) []chunk.Chunk {
		return chunk.Split(text, chunk.Options{
			MaxTokens: max, Window: window, Count: count, Lang: lang, Path: path,
		})
	}
}
