package zenith

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/ingest/chunk"
	"github.com/shramanb113/ZENITH/internal/store/storage/wal"
)

// A document longer than the embedding model's window is stored in parts, each
// short enough for the model to read whole, under ids "<id>||c<n>". Callers
// cannot use "||" in an id, so parts never collide with their documents, and
// every method that takes or returns a document id deals in the caller's id.

// The default model reads defaultWindow tokens and a long document is cut into
// parts of wideChunkTokens; a model with a shorter window gets
// defaultChunkTokens. Measured on restic code search (design/EVAL.md).
const (
	defaultWindow      = 512
	wideChunkTokens    = 400
	defaultChunkTokens = 200
)

// defaultPartSize is the part size for a model that reads budget tokens.
func defaultPartSize(budget int) int {
	if budget >= wideChunkTokens {
		return wideChunkTokens
	}
	return defaultChunkTokens
}

// ChunkOptions controls how a document too long for the embedding model is cut.
type ChunkOptions struct {
	MaxTokens int  // tokens per part; 0 = 400, or 200 for a model that reads fewer; never more than it reads
	Window    int  // tokens the model reads; 0 = 512 for gte-small, else the model's own. Experimental.
	Disabled  bool // store every document whole, however long
}

// WithChunking changes how long documents are cut into parts.
func WithChunking(c ChunkOptions) Option {
	return func(o *options) error {
		if c.MaxTokens < 0 || c.Window < 0 {
			return fmt.Errorf("%w: chunk sizes cannot be negative", ErrInvalidOption)
		}
		o.chunking = c
		return nil
	}
}

// Attributes that place a part in its document.
var positionAttrs = chunkid.PositionAttrs

// callerAttrs converts attributes given with a document, which may not claim a
// position: those names are ZENITH's to set.
func callerAttrs(attrs Attrs) (index.Attrs, error) {
	for _, name := range positionAttrs {
		if _, has := attrs[name]; has {
			return nil, fmt.Errorf("%w: attribute %q is reserved", ErrInvalidOption, name)
		}
	}
	return toIndexAttrs(attrs)
}

// partStats counts stored parts and the documents they make up, so that Count
// can report documents. It is computed on first use and then kept current by
// the write path, which holds db.mu exclusively.
type partStats struct {
	mu          sync.Mutex
	known       bool
	parts, docs int
}

// isPart reports whether id names a part of a document.
func isPart(id string) (chunkid.Ref, bool) {
	ref, ok := chunkid.Parse(id)
	return ref, ok && ref.Kind == "part"
}

// docWrite is one document's change: passages to store and stored ids to drop.
type docWrite struct {
	puts []index.BatchDoc
	dels []string
}

// split cuts d into parts if the model cannot read it whole.
func (db *DB) split(d index.BatchDoc) (puts []index.BatchDoc, embed []string) {
	if db.counter == nil || db.counter.CountTokens(d.Text) <= db.counter.TokenBudget() {
		return []index.BatchDoc{d}, []string{d.Text}
	}
	budget := db.counter.TokenBudget()
	max := db.opts.chunking.MaxTokens
	if max == 0 {
		max = defaultPartSize(budget)
	}
	lang := chunk.LangOf(d.ID)
	if lang == chunk.Prose {
		lang = chunk.Markdown // headings are the commonest structure in added text
	}
	for i, c := range chunk.Split(d.Text, chunk.Options{
		MaxTokens: min(max, budget), Window: budget, Count: db.counter.CountTokens,
		Lang: lang,
	}) {
		attrs := make(index.Attrs, len(d.Attrs)+len(positionAttrs))
		for k, v := range d.Attrs {
			attrs[k] = v
		}
		number := func(name string, n int) {
			attrs[name] = index.AttrValue{Kind: index.AttrNumber, N: float64(n)}
		}
		number("_part", i)
		number("_start", c.Start)
		number("_end", c.End)
		number("_line", c.Line)
		number("_line_end", c.LineEnd)
		delete(attrs, "_heading")
		if c.Heading != "" {
			attrs["_heading"] = index.AttrValue{Kind: index.AttrString, S: c.Heading}
		}
		puts = append(puts, index.BatchDoc{ID: chunkid.Part(d.ID, i), Text: c.Text, Attrs: attrs})
		embed = append(embed, c.Embed)
	}
	return puts, embed
}

// storedIDs lists the ids the document id occupies: itself, or its parts.
// Caller holds db.mu.
func (db *DB) storedIDs(id string) []string {
	var out []string
	if _, ok := db.engine.GetText(id); ok {
		out = append(out, id)
	}
	for i := 0; ; i++ {
		part := chunkid.Part(id, i)
		if _, ok := db.engine.GetText(part); !ok {
			return out
		}
		out = append(out, part)
	}
}

// commitOptions adjusts a commit.
type commitOptions struct {
	atomic   bool
	embeds   map[string]string        // id → what to embed, for documents stored whole
	progress func(done, total int)    // see FileOnProgress
	turn     func()                   // if set, waited on after embedding, before storing
	drop     func() ([]string, error) // further stored ids to delete, read under db.mu
}

// dropLocked lists the passages of the version of id that puts does not
// replace. Caller holds db.mu.
func (db *DB) dropLocked(id string, puts []index.BatchDoc) []string {
	keep := make(map[string]bool, len(puts))
	for _, p := range puts {
		keep[p.ID] = true
	}
	var dels []string
	for _, stored := range db.storedIDs(id) {
		if !keep[stored] {
			dels = append(dels, stored)
		}
	}
	return dels
}

// writable reports why nothing can be written, if nothing can.
func (db *DB) writable() error {
	if db.closed.Load() {
		return db.errClosed()
	}
	if db.opts.readOnly {
		return ErrReadOnly
	}
	return nil
}

// embedStep is how many passages are embedded between checks of the context.
const embedStep = 128

// prepare cuts and embeds docs. It takes no part of db.mu, so that reads carry
// on however much there is to embed. The vectors are computed once and used for
// both the log (so replay never re-embeds) and the index.
func (db *DB) prepare(ctx context.Context, docs []index.BatchDoc, embeds map[string]string, progress func(done, total int)) (_ []docWrite, err error) {
	if db.remote {
		caller := ctx
		var done func()
		ctx, done = db.useRemote(ctx)
		defer done()
		defer func() { err = db.closedDuring(caller, err) }()
	} else {
		db.embedding.RLock()
		defer db.embedding.RUnlock()
	}
	if err := db.writable(); err != nil {
		return nil, err
	}

	writes := make([]docWrite, len(docs))
	var texts []string
	for i, d := range docs {
		puts, embed := db.split(d)
		if e := embeds[d.ID]; e != "" && len(puts) == 1 && puts[0].ID == d.ID {
			embed[0] = e
		}
		writes[i] = docWrite{puts: puts}
		texts = append(texts, embed...)
	}

	// In steps, so that a large file reports progress and can be cancelled.
	// The step is a multiple of the engine's own batch: the vectors are the
	// same as in one call.
	step := len(texts)
	if progress != nil || len(texts) > embedStep {
		step = embedStep
	}
	vecs := make([][]float32, 0, len(texts))
	for from := 0; from < len(texts); from += step {
		if err := ctx.Err(); err != nil {
			return nil, prefixed(err)
		}
		part := texts[from:min(from+step, len(texts))]
		var got [][]float32
		if db.strict {
			// Every vector or nothing: a document stored without one would be
			// missing from semantic search with nothing to show it.
			if got, err = db.engine.EmbedTextsStrict(ctx, part); err != nil {
				return nil, db.embedFailure("", err)
			}
		} else if len(texts) == 1 {
			got = [][]float32{db.engine.EmbedText(ctx, part[0])}
		} else {
			got = db.engine.EmbedTexts(ctx, part)
		}
		vecs = append(vecs, got...)
		if progress != nil {
			progress(len(vecs), len(texts))
		}
	}
	n := 0
	for _, w := range writes {
		for j := range w.puts {
			w.puts[j].Vector = vecs[n]
			n++
		}
	}
	if db.wantsGroups() && !sentencesDeferred(ctx) {
		var puts []*index.BatchDoc
		for _, w := range writes {
			for j := range w.puts {
				puts = append(puts, &w.puts[j])
			}
		}
		missing, gerr := db.engine.AttachGroups(ctx, puts)
		// A cancelled call stores nothing, rather than documents that are
		// silently missing their groups.
		if err := ctx.Err(); err != nil {
			return nil, prefixed(err)
		}
		if len(missing) > 0 {
			slog.Warn(fmt.Sprintf("zenith: %d of %d documents have no sentence vectors because embedding failed; "+
				"they are stored and searched whole. Add them again, or run 'zenith index', once the model answers",
				documentsOf(missing), documentsOf(puts)), "error", gerr)
		}
	}
	return writes, nil
}

// documentsOf counts the documents that passages belong to.
func documentsOf(passages []*index.BatchDoc) int {
	seen := make(map[string]bool, len(passages))
	for _, p := range passages {
		id := p.ID
		if ref, ok := chunkid.Parse(id); ok {
			id = ref.Doc
		}
		seen[id] = true
	}
	return len(seen)
}

// commit stores docs, which are validated and sorted by id. With atomic set,
// all of them are one log entry; otherwise each document is all or nothing.
func (db *DB) commit(ctx context.Context, docs []index.BatchDoc, o commitOptions) error {
	if o.progress == nil {
		o.progress, _ = ctx.Value(progressKey{}).(func(done, total int))
	}
	writes, err := db.prepare(ctx, docs, o.embeds, o.progress)
	if err != nil {
		return err
	}
	if o.turn != nil {
		o.turn()
	}

	db.mu.Lock()
	defer db.mu.Unlock()
	if err := db.writable(); err != nil {
		return err
	}
	// Cancelled while embedding ended or while waiting for the lock: the last
	// point at which nothing has been stored.
	if err := ctx.Err(); err != nil {
		return prefixed(err)
	}
	for i, d := range docs {
		writes[i].dels = db.dropLocked(d.ID, writes[i].puts)
	}

	if db.opts.memoryLimitBytes > 0 {
		fresh := 0
		for _, w := range writes {
			for _, p := range w.puts {
				if _, exists := db.engine.GetText(p.ID); !exists {
					fresh++
				}
			}
		}
		if db.estimatedBytesLocked(fresh) > db.opts.memoryLimitBytes {
			return ErrIndexFull
		}
	}

	if o.drop != nil {
		dels, err := o.drop()
		if err != nil {
			return err
		}
		if len(dels) > 0 {
			writes = append(writes, docWrite{dels: dels})
		}
	}
	return db.writeLocked(ctx, writes, o.atomic)
}

// writeLocked logs the writes and applies them. Caller holds db.mu.
func (db *DB) writeLocked(ctx context.Context, writes []docWrite, atomic bool) error {
	var puts []index.BatchDoc
	var dels []string
	var entries, flat []*wal.Record
	for _, w := range writes {
		var recs []*wal.Record
		for _, id := range w.dels {
			recs = append(recs, &wal.Record{Op: wal.OpTypeDelete, Key: []byte(id)})
		}
		for _, p := range w.puts {
			recs = append(recs, &wal.Record{Op: wal.OpTypePut, Key: []byte(p.ID), Value: withWALGroups(encodeWALValue(p.Text, p.Vector, p.Attrs), p.Groups)})
		}
		puts = append(puts, w.puts...)
		dels = append(dels, w.dels...)
		flat = append(flat, recs...)
		if db.docWAL == nil || atomic || len(recs) == 0 {
			continue
		}
		entry := recs[0]
		if len(recs) > 1 {
			var err error
			if entry, err = wal.BatchRecord(recs); err != nil {
				return fmt.Errorf("zenith: wal: %w", err)
			}
		}
		entries = append(entries, entry)
	}

	if db.docWAL != nil && len(flat) > 0 {
		// The log carries vectors but not which model made them: the manifest
		// does, so there is one before the first record.
		err := db.engine.Bind(db.path)
		if err != nil {
			return prefixed(err)
		}
		switch {
		case atomic || len(flat) == 1 && flat[0].Op == wal.OpTypeDelete:
			if len(flat) == 1 {
				_, err = db.docWAL.Append(ctx, flat[0])
			} else {
				_, err = db.docWAL.AppendAtomic(ctx, flat)
			}
		case len(entries) == 1:
			_, err = db.docWAL.Append(ctx, entries[0])
		default:
			_, err = db.docWAL.AppendBatch(ctx, entries)
		}
		if err != nil {
			return fmt.Errorf("zenith: wal: %w", err)
		}
	}

	db.countParts(puts, dels)
	for _, p := range puts {
		db.owned.note(p.ID)
	}
	for _, id := range dels {
		if err := db.engine.Remove(ctx, id); err != nil {
			return prefixed(err)
		}
	}
	switch len(puts) {
	case 0:
	case 1:
		if err := db.engine.AddDoc(ctx, puts[0]); err != nil {
			return prefixed(err)
		}
	default:
		if err := db.engine.AddBatch(ctx, puts); err != nil {
			return prefixed(err)
		}
	}
	db.checkpointIfWALTooLarge()
	return nil
}

// countParts keeps the part counts current. It runs before the change is
// applied, so that it can tell new ids from replaced ones.
func (db *DB) countParts(puts []index.BatchDoc, dels []string) {
	if !db.parts.known {
		return
	}
	add := func(id string, delta int) {
		ref, ok := isPart(id)
		if !ok {
			return
		}
		if _, exists := db.engine.GetText(id); exists == (delta > 0) {
			return // replacing a part, or deleting one that is not there
		}
		db.parts.parts += delta
		if ref.Index == 0 {
			db.parts.docs += delta
		}
	}
	for _, id := range dels {
		add(id, -1)
	}
	for _, p := range puts {
		add(p.ID, 1)
	}
}

// documentCount is the number of documents as callers see them. Caller holds db.mu.
func (db *DB) documentCount() int {
	db.parts.mu.Lock()
	defer db.parts.mu.Unlock()
	if !db.parts.known {
		db.parts.parts, db.parts.docs = 0, 0
		for _, id := range db.engine.IDsWithPrefix("") {
			if ref, ok := isPart(id); ok {
				db.parts.parts++
				if ref.Index == 0 {
					db.parts.docs++
				}
			}
		}
		db.parts.known = true
	}
	return db.engine.Count() - db.parts.parts + db.parts.docs
}

// documentIDs turns stored ids into the sorted ids of their documents that
// start with prefix.
func documentIDs(stored []string, prefix string) []string {
	out := make([]string, 0, len(stored))
	for _, id := range stored {
		if ref, ok := isPart(id); ok {
			id = ref.Doc
		}
		if strings.HasPrefix(id, prefix) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// joinParts reassembles a document stored in parts. Caller holds db.mu.
func (db *DB) joinParts(id string) (string, bool, error) {
	var b strings.Builder
	for i := 0; ; i++ {
		part := chunkid.Part(id, i)
		text, ok := db.engine.GetText(part)
		if !ok {
			return b.String(), i > 0, nil
		}
		if at, ok := db.engine.GetAttrs(part)["_start"]; !ok || int(at.N) != b.Len() {
			return "", false, fmt.Errorf("zenith: document %q is damaged: part %d does not follow part %d", id, i, i-1)
		}
		b.WriteString(text)
	}
}

// removeLocked deletes stored ids as one log entry.
func (db *DB) removeLocked(ctx context.Context, ids []string) error {
	return db.writeLocked(ctx, []docWrite{{dels: ids}}, true)
}

// Passages reports how many pieces the document id is stored as: 0 if it is not
// stored, 1 if it is whole, more if it was too long to embed in one.
func (db *DB) Passages(id string) int {
	if db == nil || db.closed.Load() {
		return 0
	}
	db.mu.RLock()
	defer db.mu.RUnlock()
	return len(db.storedIDs(id))
}
