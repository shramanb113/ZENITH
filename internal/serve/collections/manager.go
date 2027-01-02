// Package collections manages persistent, multi-tenant ZENITH collections:
// each collection is its own durable *zenith.DB, lazily opened on first use
// and idle-closed or LRU-evicted to bound memory and file descriptors. It has
// no HTTP code; see internal/serve/sidecar/collections_http.go for the wire layer.
package collections

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/serve/metrics"
	"github.com/shramanb113/ZENITH/pkg/zenith"

	"github.com/shramanb113/ZENITH/internal/panics"
)

// registeredRoots prevents two Managers in this process from managing the
// same root directory at once (mirrors pkg/zenith's own inProcReg).
var registeredRoots sync.Map // map[string]struct{}, keyed by filepath.Abs(root)

// Config configures a Manager. Zero values take the defaults noted.
type Config struct {
	Root           string          // required; created with MkdirAll(0o700) if missing
	Embedder       zenith.Embedder // nil = BM25 only (zenith.WithBM25Only())
	MaxCollections int             // default 1000
	DefaultMaxDocs int             // default 1_000_000
	DefaultMaxBody int64           // default 8 << 20 (8 MiB)
	MaxOpen        int             // default 64
	IdleClose      time.Duration   // default 10 * time.Minute
	// Shared says other processes may use Root too: a collection is then let go
	// soon after use, a locked one is waited for, and what others created,
	// changed or deleted is picked up.
	Shared   bool
	LockWait time.Duration // how long a Shared manager waits; default 30s
	Now      func() time.Time
	Log      *slog.Logger
	// QueryCacheRedisAddr, when set, enables a shared Redis L2 query-result
	// cache tier across every collection this Manager opens. Each
	// collection automatically gets its own ID as the cache namespace (see
	// openOpts), so collections never see each other's cached results on
	// the shared Redis. "" (default) keeps every collection's cache
	// in-process (L1) only.
	QueryCacheRedisAddr string
	// QueryCacheSize overrides the L1 entry count every collection's
	// zenith.DB uses (default: zenith's own default, 1000). <= 0 (the Go
	// zero value included) leaves that default in place; there is
	// currently no way to force-disable every collection's query cache
	// through this field specifically (0 means "unconfigured" here, the
	// same convention every other numeric field on this Config already
	// uses) — open a direct zenith.DB with zenith.WithQueryCacheSize(0)
	// for that one collection if you need it.
	QueryCacheSize int
	// QueryCacheTTL overrides the L2 (Redis) entry TTL (default: 5m). Has
	// no effect unless QueryCacheRedisAddr is also set. <= 0 leaves the
	// default in place.
	QueryCacheTTL time.Duration
	// QueryCacheSemanticThreshold enables near-duplicate query-cache
	// matching for every collection above this cosine similarity (default:
	// 0, disabled). See zenith.WithQueryCacheSemanticThreshold.
	QueryCacheSemanticThreshold float64
	// ANNThresholdBandPct enables latency-adaptive ANN-vs-exact banding for
	// every collection (default: 0, disabled). See
	// zenith.WithANNThresholdBand.
	ANNThresholdBandPct float64
}

// CreateOptions customizes a single collection's quotas at Create time.
type CreateOptions struct {
	MaxDocs      int   // 0 = DefaultMaxDocs; else must be 1..10_000_000
	MaxBodyBytes int64 // 0 = DefaultMaxBody; else must be 1024..64<<20
}

// Info is a point-in-time snapshot of one collection's state.
type Info struct {
	ID            string    `json:"id"`
	Embedder      string    `json:"embedder"`
	CreatedAt     time.Time `json:"created_at"`
	LastUsed      time.Time `json:"last_used,omitempty"` // zero until first use since process start
	DocCount      int       `json:"doc_count"`
	DocCountExact bool      `json:"doc_count_exact"`
	MaxDocs       int       `json:"max_docs"`
	MaxBodyBytes  int64     `json:"max_body_bytes"`
	Open          bool      `json:"open"`
	DiskBytes     int64     `json:"disk_bytes,omitempty"` // Stat only
	WALBytes      int64     `json:"wal_bytes,omitempty"`  // Stat only
}

// UpsertResult reports the outcome of a Manager.Upsert call.
type UpsertResult struct{ Upserted, New, DocCount int }

// entry is one collection's bookkeeping. life guards open/close/delete
// against concurrent data-plane use; writeMu serialises writes to meta (both
// the in-memory copy and the on-disk file) and to the underlying db for
// Upsert/DeleteDoc. lastUsed and elem are Manager-level LRU bookkeeping and
// are only ever touched under Manager.mu.
type entry struct {
	id      string
	dir     string
	life    sync.RWMutex
	db      *zenith.DB // nil when closed; guarded by life
	deleted bool       // guarded by life
	writeMu sync.Mutex // serialises writes; held while a document is embedded
	metaMu  sync.Mutex // held briefly, so reading meta never waits for a write
	meta    Meta       // guarded by metaMu; writers change it through setMeta

	lastUsed time.Time     // guarded by Manager.mu
	elem     *list.Element // guarded by Manager.mu; nil when not in openLRU
}

// Manager owns a directory of persistent collections, each a lazily opened
// *zenith.DB. Safe for concurrent use.
type Manager struct {
	cfg     Config
	embName string // EmbedderName(cfg.Embedder), computed once
	rootKey string // filepath.Abs(cfg.Root), for registeredRoots

	mu       sync.Mutex
	creating map[string]bool // ids a Create of this Manager is working on
	entries  map[string]*entry
	openLRU  *list.List // front = most recently used; values are *entry
	closed   bool

	// Sentence vectors being added after AddDirSearchableFirst returned.
	bg       context.Context
	bgCancel context.CancelFunc
	bgWork   sync.WaitGroup
}

// EmbedderName identifies e for storage in Meta.Embedder. nil means
// BM25-only; an embedder that doesn't implement embedding.Named is recorded
// as "unknown" rather than checked for a mismatch on reopen.
func EmbedderName(e zenith.Embedder) string {
	if e == nil {
		return "none:bm25-only"
	}
	if n, ok := e.(embedding.Named); ok {
		return n.Name()
	}
	return "unknown"
}

// New opens (or creates) the collections root and scans it for existing
// collections. Opening a Manager on a root another live Manager in this
// process already manages returns ErrRootInUse.
func New(cfg Config) (*Manager, error) {
	if cfg.Root == "" {
		return nil, fmt.Errorf("collections: Config.Root is required")
	}
	if cfg.MaxCollections <= 0 {
		cfg.MaxCollections = 1000
	}
	if cfg.DefaultMaxDocs <= 0 {
		cfg.DefaultMaxDocs = 1_000_000
	}
	if cfg.DefaultMaxBody <= 0 {
		cfg.DefaultMaxBody = 8 << 20
	}
	if cfg.MaxOpen <= 0 {
		cfg.MaxOpen = 64
	}
	if cfg.IdleClose <= 0 {
		cfg.IdleClose = 10 * time.Minute
	}
	if cfg.LockWait <= 0 {
		cfg.LockWait = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}

	if err := os.MkdirAll(cfg.Root, 0o700); err != nil {
		return nil, fmt.Errorf("collections: root: %w", err)
	}
	absRoot, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, fmt.Errorf("collections: root: %w", err)
	}
	if _, loaded := registeredRoots.LoadOrStore(absRoot, struct{}{}); loaded {
		return nil, ErrRootInUse
	}

	m := &Manager{
		cfg:     cfg,
		embName: EmbedderName(cfg.Embedder),
		rootKey: absRoot,
		entries: make(map[string]*entry),

		creating: make(map[string]bool),
		openLRU:  list.New(),
	}
	m.bg, m.bgCancel = context.WithCancel(context.Background())
	if err := m.scan(); err != nil {
		registeredRoots.Delete(absRoot)
		return nil, err
	}
	return m, nil
}

// scan clears interrupted deletes, then loads metadata for every remaining
// subdirectory. Nothing is opened; a directory whose metadata can't be read
// is logged and skipped, never deleted.
func (m *Manager) scan() error {
	dirEntries, err := os.ReadDir(m.cfg.Root)
	if err != nil {
		return fmt.Errorf("collections: scan root: %w", err)
	}

	for _, d := range dirEntries {
		if d.IsDir() && strings.HasPrefix(d.Name(), ".trash-") {
			_ = os.RemoveAll(filepath.Join(m.cfg.Root, d.Name()))
		}
	}

	for _, d := range dirEntries {
		name := d.Name()
		if !d.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		dir := filepath.Join(m.cfg.Root, name)
		meta, err := readMeta(dir)
		if err != nil {
			m.cfg.Log.Error("collections: skipping unreadable collection", "dir", name, "error", err)
			continue
		}

		m.entries[name] = &entry{id: name, dir: dir, meta: meta}
		metrics.CollectionDocuments.WithLabelValues(name).Set(float64(meta.DocCount))
	}
	m.refreshCollectionsGauge()
	return nil
}

// refreshCollectionsGauge recomputes zenith_collections{state} from the
// manager's actual entry/open-LRU state, rather than incrementing/
// decrementing it at every call site (which would drift silently if any
// error path forgot to undo an increment). Called after every state change
// below, plus once per Sweep.
func (m *Manager) refreshCollectionsGauge() {
	total, open := m.Counts()
	metrics.Collections.WithLabelValues("open").Set(float64(open))
	metrics.Collections.WithLabelValues("closed").Set(float64(total - open))
}

// openOpts returns the zenith.Open options shared by every collection,
// specialized per collection id so a shared Redis (if configured) never lets
// one collection's cached results collide with another's.
func (m *Manager) openOpts(id string) []zenith.Option {
	opts := make([]zenith.Option, 0, 10)
	opts = append(opts, zenith.WithoutWordVectors(), zenith.WithLimit(100), zenith.WithQueryCacheNamespace(id),
		zenith.WithQueryCacheObserver(metrics.NewQueryCacheObserver()))
	if m.cfg.QueryCacheRedisAddr != "" {
		opts = append(opts, zenith.WithQueryCacheRedisAddr(m.cfg.QueryCacheRedisAddr))
	}
	if m.cfg.QueryCacheSize > 0 {
		opts = append(opts, zenith.WithQueryCacheSize(m.cfg.QueryCacheSize))
	}
	if m.cfg.QueryCacheTTL > 0 {
		opts = append(opts, zenith.WithQueryCacheTTL(m.cfg.QueryCacheTTL))
	}
	if m.cfg.QueryCacheSemanticThreshold > 0 {
		opts = append(opts, zenith.WithQueryCacheSemanticThreshold(m.cfg.QueryCacheSemanticThreshold))
	}
	if m.cfg.ANNThresholdBandPct > 0 {
		opts = append(opts, zenith.WithANNThresholdBand(m.cfg.ANNThresholdBandPct))
	}
	if m.cfg.Embedder != nil {
		opts = append(opts, zenith.WithEmbedder(m.cfg.Embedder))
	} else {
		opts = append(opts, zenith.WithBM25Only())
	}
	return opts
}

// acquire returns e with e.life held for read, opening its db lazily if
// necessary. The caller must call m.release(e) when done.
// layoutSample bounds the documents checked for an old layout on open.
const layoutSample = 1000

func (m *Manager) acquire(id string) (*entry, error) {
	e, err := m.entry(id)
	if err != nil {
		return nil, err
	}

	for deadline := time.Now().Add(m.cfg.LockWait); ; {
		e.life.RLock()
		if e.deleted {
			e.life.RUnlock()
			return nil, ErrNotFound
		}
		if e.db != nil {
			m.mu.Lock()
			e.lastUsed = m.cfg.Now()
			if e.elem != nil {
				m.openLRU.MoveToFront(e.elem)
			}
			m.mu.Unlock()
			return e, nil
		}
		e.life.RUnlock()

		e.life.Lock()
		if m.isClosed() { // closed while this call waited its turn
			e.life.Unlock()
			return nil, ErrShuttingDown
		}
		if !e.deleted && e.db == nil {
			// Always: another process may have written since, shared or not.
			if !e.reload() {
				e.life.Unlock()
				m.forget(e)
				return nil, ErrNotFound
			}
			db, err := zenith.Open(filepath.Join(e.dir, "index.db"), m.openOpts(id)...)
			if err != nil {
				e.life.Unlock()
				if m.cfg.Shared && errors.Is(err, zenith.ErrLocked) && time.Now().Before(deadline) {
					time.Sleep(50 * time.Millisecond)
					continue
				}
				return nil, err
			}
			e.db = db
			if e.metaSnapshot().Dirty { // a write was cut short
				if err := e.recount(); err != nil {
					slog.Warn("collections: cannot save the recounted documents", "collection", id, "error", err)
				}
			}
			if stale, checked := db.StaleLayout(layoutSample); stale > 0 {
				slog.Warn("collection holds documents stored in an older layout or without sentence vectors; add them again to update them",
					"collection", id, "stale", stale, "checked", checked)
			}
			m.mu.Lock()
			e.elem = m.openLRU.PushFront(e)
			e.lastUsed = m.cfg.Now()
			m.mu.Unlock()
			metrics.CollectionLifecycleTotal.WithLabelValues("opened").Inc()
			m.refreshCollectionsGauge()
		}
		e.life.Unlock()
		go m.enforceMaxOpen()
	}
}

// lookup returns e with e.life held for read, without opening its db. Used
// by the metadata-only operations (RotateKey, CheckKey, MaxBody, Stat) so
// reading a collection's quota or key never forces it open.
func (m *Manager) lookup(id string) (*entry, error) {
	e, err := m.entry(id)
	if err != nil {
		return nil, err
	}
	e.life.RLock()
	if e.deleted {
		e.life.RUnlock()
		return nil, ErrNotFound
	}
	return e, nil
}

// release ends a use of e. A collection in use cannot be closed, so the open
// cap is applied again here.
func (m *Manager) release(e *entry) {
	e.life.RUnlock()
	m.mu.Lock()
	over := !m.closed && m.openLRU.Len() > m.cfg.MaxOpen
	m.mu.Unlock()
	if over {
		go m.enforceMaxOpen()
	}
}

func (e *entry) metaSnapshot() Meta {
	e.metaMu.Lock()
	defer e.metaMu.Unlock()
	return e.meta
}

// setMeta changes the metadata and saves it. If it cannot be saved, the change
// is undone.
func (e *entry) setMeta(change func(*Meta)) error {
	e.metaMu.Lock()
	defer e.metaMu.Unlock()
	old := e.meta
	change(&e.meta)
	if err := writeMeta(e.dir, e.meta); err != nil {
		e.meta = old
		return err
	}
	return nil
}

// recount takes the document count from the open index.
func (e *entry) recount() error {
	n := e.db.Count()
	return e.setMeta(func(m *Meta) { m.DocCount, m.Dirty = n, false })
}

// With runs fn with id's db open, holding it open for fn's duration.
func (m *Manager) With(ctx context.Context, id string, fn func(db *zenith.DB) error) error {
	e, err := m.acquire(id)
	if err != nil {
		return err
	}
	defer m.release(e)
	return fn(e.db)
}

// openIndex is replaced in tests.
var openIndex = zenith.Open

// awaitMeta gives another process that is creating the collection in dir time
// to finish, so that it can be used as soon as Create says it exists.
func (m *Manager) awaitMeta(dir string) {
	if !m.cfg.Shared {
		return
	}
	for deadline := time.Now().Add(min(m.cfg.LockWait, 5*time.Second)); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := readMeta(dir); err == nil {
			return
		}
	}
}

// noMeta reports whether dir is a folder with no metadata file at all. One that
// cannot be read is not replaced.
func noMeta(dir string) bool {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, metaFileName))
	return os.IsNotExist(err)
}

// Create provisions a new collection and returns its info plus its
// plaintext API key (shown only here and by RotateKey).
func (m *Manager) Create(id string, o CreateOptions) (Info, string, error) {
	if !ValidID(id) {
		return Info{}, "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}

	maxDocs := o.MaxDocs
	switch {
	case maxDocs == 0:
		maxDocs = m.cfg.DefaultMaxDocs
	case maxDocs < 1 || maxDocs > 10_000_000:
		return Info{}, "", fmt.Errorf("%w: max_docs must be 1..10000000", zenith.ErrInvalidOption)
	}
	maxBody := o.MaxBodyBytes
	switch {
	case maxBody == 0:
		maxBody = m.cfg.DefaultMaxBody
	case maxBody < 1024 || maxBody > 64<<20:
		return Info{}, "", fmt.Errorf("%w: max_body_bytes must be 1024..%d", zenith.ErrInvalidOption, 64<<20)
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return Info{}, "", ErrShuttingDown
	}
	// Existing first: at the limit, a caller that creates before writing must
	// still be told the collection is there.
	if _, exists := m.entries[id]; exists {
		m.mu.Unlock()
		return Info{}, "", ErrExists
	}
	if len(m.entries) >= m.cfg.MaxCollections {
		m.mu.Unlock()
		// One that another process made is there too, though not listed yet.
		if _, err := os.Stat(filepath.Join(m.cfg.Root, id, metaFileName)); err == nil {
			return Info{}, "", ErrExists
		}
		return Info{}, "", ErrTooManyCollections
	}
	busy := m.creating[id]
	m.creating[id] = true
	m.mu.Unlock()

	dir := filepath.Join(m.cfg.Root, id)
	if busy {
		m.awaitMeta(dir)
		return Info{}, "", ErrExists
	}
	defer func() {
		m.mu.Lock()
		delete(m.creating, id)
		m.mu.Unlock()
	}()

	// A folder that is there without metadata may be what a process killed
	// while creating the collection left; holding the index lock tells.
	adopting := false
	if err := os.Mkdir(dir, 0o700); err != nil {
		if !os.IsExist(err) {
			return Info{}, "", err
		}
		m.awaitMeta(dir)
		if !noMeta(dir) {
			return Info{}, "", ErrExists
		}
		adopting = true
	}
	// Never remove a folder this call did not make.
	remove := func() {
		if !adopting {
			os.RemoveAll(dir)
		}
	}

	plain, keyHash, err := newKey()
	if err != nil {
		remove()
		return Info{}, "", err
	}

	// The metadata is what other processes find a collection by, so it is
	// written last: until then nobody else can be using the folder, and it is
	// safe to remove.
	db, err := openIndex(filepath.Join(dir, "index.db"), m.openOpts(id)...)
	if err != nil {
		if adopting {
			return Info{}, "", ErrExists // locked or damaged: not ours to finish
		}
		if !errors.Is(err, zenith.ErrLocked) {
			remove()
		}
		return Info{}, "", err
	}
	discard := func() {
		_ = db.Close()
		remove()
	}
	// Another process may have finished the collection before the lock was ours.
	// An interrupted creation left no documents, so a folder with some is not one.
	if !noMeta(dir) || (adopting && db.Count() > 0) {
		_ = db.Close()
		return Info{}, "", ErrExists
	}

	now := m.cfg.Now()
	meta := Meta{
		Version: 1, ID: id, CreatedAt: now, Embedder: m.embName,
		KeySHA256: keyHash, MaxDocs: maxDocs, MaxBodyBytes: maxBody,
	}
	if m.isClosed() {
		discard()
		return Info{}, "", ErrShuttingDown
	}
	if err := writeMeta(dir, meta); err != nil {
		discard()
		return Info{}, "", err
	}

	e := &entry{id: id, dir: dir, db: db, meta: meta, lastUsed: now}
	m.mu.Lock()
	if m.closed { // CloseAll ran meanwhile and will not see this one
		m.mu.Unlock()
		_ = db.Close() // published, so it may be in use elsewhere: keep it
		return Info{}, "", ErrShuttingDown
	}
	e.elem = m.openLRU.PushFront(e)
	m.entries[id] = e
	m.mu.Unlock()
	go m.enforceMaxOpen()

	metrics.CollectionDocuments.WithLabelValues(id).Set(0)
	metrics.CollectionLifecycleTotal.WithLabelValues("created").Inc()
	metrics.CollectionLifecycleTotal.WithLabelValues("opened").Inc()
	m.refreshCollectionsGauge()

	info := Info{
		ID: id, Embedder: meta.Embedder, CreatedAt: now, LastUsed: now,
		DocCount: 0, DocCountExact: true, MaxDocs: maxDocs, MaxBodyBytes: maxBody, Open: true,
	}
	return info, plain, nil
}

// Delete removes a collection permanently: it is closed, its directory moved
// aside and removed, and it is dropped from the manager's bookkeeping.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	e, ok := m.entries[id]
	m.mu.Unlock()
	if !ok {
		return ErrNotFound
	}

	e.life.Lock()
	defer e.life.Unlock()
	if e.deleted {
		return ErrNotFound
	}
	e.deleted = true
	if e.db != nil {
		if err := e.db.Close(); err != nil {
			m.cfg.Log.Error("collections: close before delete failed", "id", id, "error", err)
		}
		e.db = nil
	}

	trash := filepath.Join(m.cfg.Root, fmt.Sprintf(".trash-%s-%d", id, m.cfg.Now().UnixNano()))
	if err := os.Rename(e.dir, trash); err != nil {
		// Nothing was removed: the collection stays, to be deleted again.
		e.deleted = false
		m.mu.Lock()
		if e.elem != nil {
			m.openLRU.Remove(e.elem)
			e.elem = nil
		}
		m.mu.Unlock()
		m.refreshCollectionsGauge()
		return fmt.Errorf("collections: delete %s: %w", id, err)
	} else if err := os.RemoveAll(trash); err != nil {
		m.cfg.Log.Error("collections: trash cleanup failed", "id", id, "error", err)
	}

	m.mu.Lock()
	delete(m.entries, id)
	if e.elem != nil {
		m.openLRU.Remove(e.elem)
		e.elem = nil
	}
	m.mu.Unlock()

	metrics.CollectionLifecycleTotal.WithLabelValues("deleted").Inc()
	m.refreshCollectionsGauge()
	metrics.ForgetCollection(id)
	return nil
}

// List returns every collection's Info, sorted by id. It never walks disk
// (no DiskBytes/WALBytes); use Stat for a single collection's sizes.
func (m *Manager) List() []Info {
	if m.cfg.Shared {
		m.rescan()
	}
	m.mu.Lock()
	ids := make([]string, 0, len(m.entries))
	ents := make([]*entry, 0, len(m.entries))
	for id, e := range m.entries {
		ids = append(ids, id)
		ents = append(ents, e)
	}
	m.mu.Unlock()

	sort.Sort(&entriesByID{ids: ids, ents: ents})

	out := make([]Info, len(ents))
	for i, e := range ents {
		out[i] = m.infoFromEntry(e)
	}
	return out
}

// entriesByID sorts ids and ents together by id.
type entriesByID struct {
	ids  []string
	ents []*entry
}

func (s *entriesByID) Len() int           { return len(s.ids) }
func (s *entriesByID) Less(i, j int) bool { return s.ids[i] < s.ids[j] }
func (s *entriesByID) Swap(i, j int) {
	s.ids[i], s.ids[j] = s.ids[j], s.ids[i]
	s.ents[i], s.ents[j] = s.ents[j], s.ents[i]
}

func (m *Manager) infoFromEntry(e *entry) Info {
	meta := e.metaSnapshot()

	e.life.RLock()
	open := e.db != nil
	m.release(e)

	m.mu.Lock()
	lastUsed := e.lastUsed
	m.mu.Unlock()

	return Info{
		ID: meta.ID, Embedder: meta.Embedder, CreatedAt: meta.CreatedAt, LastUsed: lastUsed,
		DocCount: meta.DocCount, DocCountExact: !meta.Dirty,
		MaxDocs: meta.MaxDocs, MaxBodyBytes: meta.MaxBodyBytes, Open: open,
	}
}

// Stat returns id's Info including a live walk of its on-disk size.
func (m *Manager) Stat(id string) (Info, error) {
	e, err := m.lookup(id)
	if err != nil {
		return Info{}, err
	}
	info := m.infoFromEntry(e)
	m.release(e)

	info.DiskBytes = dirSize(e.dir)
	info.WALBytes = walSize(e.dir)
	return info, nil
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func walSize(dir string) int64 {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, ent := range ents {
		name := ent.Name()
		if name == "index.db.wal" || strings.HasPrefix(name, "index.db.wal.old-") {
			if info, err := ent.Info(); err == nil {
				total += info.Size()
			}
		}
	}
	return total
}

// RotateKey replaces id's API key and returns the new plaintext key. The old
// key stops matching CheckKey immediately.
func (m *Manager) RotateKey(id string) (string, error) {
	e, err := m.lookup(id)
	if err != nil {
		return "", err
	}
	defer m.release(e)

	plain, hash, err := newKey()
	if err != nil {
		return "", err
	}

	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	e.reload() // not to save an old document count over a newer one
	if err := e.setMeta(func(m *Meta) { m.KeySHA256 = hash }); err != nil {
		return "", err
	}
	return plain, nil
}

// CheckKey reports whether presented is id's current API key. Returns false
// (never an error) for a missing or deleted collection.
func (m *Manager) CheckKey(id, presented string) bool {
	e, err := m.lookup(id)
	if err != nil {
		return false
	}
	meta := e.metaSnapshot()
	m.release(e)
	return keyMatches(presented, meta.KeySHA256)
}

// MaxBody returns id's configured request-body cap.
func (m *Manager) MaxBody(id string) (int64, error) {
	e, err := m.lookup(id)
	if err != nil {
		return 0, err
	}
	meta := e.metaSnapshot()
	m.release(e)
	return meta.MaxBodyBytes, nil
}

// Upsert indexes docs into id, enforcing its document quota. On quota
// overflow nothing is written. attrs may be nil.
func (m *Manager) Upsert(ctx context.Context, id string, docs map[string]string, attrs map[string]zenith.Attrs) (UpsertResult, error) {
	e, err := m.acquire(id)
	if err != nil {
		return UpsertResult{}, err
	}
	defer m.release(e)

	e.writeMu.Lock()
	defer e.writeMu.Unlock()

	newIDs := 0
	for docID := range docs {
		if _, found, _ := e.db.Get(docID); !found {
			newIDs++
		}
	}

	before := e.metaSnapshot()
	if before.DocCount+newIDs > before.MaxDocs {
		return UpsertResult{}, ErrQuota
	}

	if err := e.setMeta(func(m *Meta) { m.DocCount, m.Dirty = before.DocCount+newIDs, true }); err != nil {
		return UpsertResult{}, err
	}

	if err := e.db.AddBatchWithAttrs(ctx, docs, attrs); err != nil {
		_ = e.recount() // part of the batch may be in
		return UpsertResult{}, err
	}

	if err := e.recount(); err != nil {
		return UpsertResult{}, err
	}

	metrics.CollectionDocuments.WithLabelValues(id).Set(float64(e.metaSnapshot().DocCount))
	metrics.CollectionDocsUpsertedTotal.WithLabelValues(id).Add(float64(len(docs)))

	return UpsertResult{Upserted: len(docs), New: newIDs, DocCount: e.metaSnapshot().DocCount}, nil
}

// DeleteDoc removes one document from id.
func (m *Manager) DeleteDoc(ctx context.Context, id, docID string) error {
	e, err := m.acquire(id)
	if err != nil {
		return err
	}
	defer m.release(e)

	e.writeMu.Lock()
	defer e.writeMu.Unlock()

	// A file is stored as passages only, so its id has no text of its own:
	// whether anything was removed shows in the count.
	_, found, _ := e.db.Get(docID)
	before := e.db.Count()
	if err := e.db.Delete(ctx, docID); err != nil {
		return err
	}
	if !found && e.db.Count() == before {
		return ErrDocNotFound
	}
	if err := e.recount(); err != nil {
		return err
	}
	metrics.CollectionDocuments.WithLabelValues(id).Set(float64(e.metaSnapshot().DocCount))
	metrics.CollectionDocsDeletedTotal.WithLabelValues(id).Inc()
	return nil
}

// GetDoc returns the original text of docID in collection id.
func (m *Manager) GetDoc(ctx context.Context, id, docID string) (string, error) {
	e, err := m.acquire(id)
	if err != nil {
		return "", err
	}
	defer m.release(e)

	text, found, err := e.db.Get(docID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrDocNotFound
	}
	return text, nil
}

// GetDocAttrs returns the metadata attrs stored with docID in collection
// id (nil, nil if it has none). Pairs with GetDoc, which returns only the
// text; split into its own method rather than widening GetDoc's signature
// because most callers (the native /v1/collections HTTP route included)
// never need attrs back out, only in for filtering.
func (m *Manager) GetDocAttrs(ctx context.Context, id, docID string) (zenith.Attrs, error) {
	e, err := m.acquire(id)
	if err != nil {
		return nil, err
	}
	defer m.release(e)

	_, found, err := e.db.Get(docID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrDocNotFound
	}
	return e.db.GetAttrs(docID)
}

// Search runs a query against collection id. Latency is measured against
// the real wall clock, not cfg.Now (which exists so tests can fast-forward
// idle/LRU timing, not to control what a real request actually took).
func (m *Manager) Search(ctx context.Context, id, query string, opts ...zenith.SearchOption) ([]zenith.Result, error) {
	res, _, err := m.SearchWithFacets(ctx, id, query, nil, 0, opts...)
	return res, err
}

// Semantic reports whether collection id is searched by meaning as well as by
// keywords.
func (m *Manager) Semantic(ctx context.Context, id string) (bool, error) {
	var semantic bool
	err := m.With(ctx, id, func(db *zenith.DB) error {
		semantic = db.Semantic()
		return nil
	})
	return semantic, err
}

// Retrieve runs zenith.DB.Retrieve against collection id: diversified,
// token-budgeted prompt context with citations. Counted in the same query
// metrics as Search.
func (m *Manager) Retrieve(ctx context.Context, id, query string, ro zenith.RetrieveOptions, opts ...zenith.SearchOption) (zenith.PromptContext, error) {
	start := time.Now()
	var pc zenith.PromptContext
	err := m.With(ctx, id, func(db *zenith.DB) error {
		var err error
		pc, err = db.Retrieve(ctx, query, ro, opts...)
		return err
	})
	metrics.CollectionQueryDuration.WithLabelValues(id).Observe(time.Since(start).Seconds())
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	metrics.CollectionQueriesTotal.WithLabelValues(id, outcome).Inc()
	return pc, err
}

// SearchWithFacets is Search plus zenith.DB.SearchWithFacets' facet counts
// (none when facetFields is empty).
func (m *Manager) SearchWithFacets(ctx context.Context, id, query string, facetFields []string, topK int, opts ...zenith.SearchOption) ([]zenith.Result, zenith.Facets, error) {
	start := time.Now()
	var res []zenith.Result
	var facets zenith.Facets
	err := m.With(ctx, id, func(db *zenith.DB) error {
		var err error
		res, facets, err = db.SearchWithFacets(ctx, query, facetFields, topK, opts...)
		return err
	})
	metrics.CollectionQueryDuration.WithLabelValues(id).Observe(time.Since(start).Seconds())
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	metrics.CollectionQueriesTotal.WithLabelValues(id, outcome).Inc()
	return res, facets, err
}

// evict closes every entry selector returns, recording reason
// ("closed_idle" or "closed_lru") against each one actually closed. selector
// runs under m.mu and must only read openLRU/lastUsed; the Close itself runs
// outside that lock since it checkpoints to disk. An entry currently in use
// (life.TryLock fails) is skipped and retried on the next sweep.
func (m *Manager) evict(reason string, selector func() []*entry) {
	var victims []*entry
	func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		victims = selector()
	}()

	closed := 0
	closeOne := func(e *entry) {
		if !e.life.TryLock() {
			return
		}
		defer e.life.Unlock()
		if e.db != nil {
			if err := e.db.Close(); err != nil {
				m.cfg.Log.Error("collections: close failed", "id", e.id, "error", err)
			}
			e.db = nil
			closed++
		}
		// Before the lock goes: a reopen after it would push a new element,
		// and removing that one would leave an open collection uncounted.
		m.mu.Lock()
		if e.elem != nil {
			m.openLRU.Remove(e.elem)
			e.elem = nil
		}
		m.mu.Unlock()
	}
	for _, e := range victims {
		closeOne(e)
	}
	if closed > 0 {
		metrics.CollectionLifecycleTotal.WithLabelValues(reason).Add(float64(closed))
		m.refreshCollectionsGauge()
	}
}

// Sweep closes every open collection idle for longer than cfg.IdleClose, and
// refreshes the per-collection disk/WAL size gauges (a live directory walk,
// same as Stat, run here instead of on every request).
func (m *Manager) Sweep() {
	if m.cfg.Shared {
		defer m.refreshCollectionsGauge()
	}
	m.evict("closed_idle", func() []*entry {
		cutoff := m.cfg.Now().Add(-m.cfg.IdleClose)
		var victims []*entry
		for el := m.openLRU.Back(); el != nil; el = el.Prev() {
			e := el.Value.(*entry)
			if e.lastUsed.Before(cutoff) {
				victims = append(victims, e)
			}
		}
		return victims
	})

	if m.cfg.Shared {
		return // swept often, to let go of collections; no sizes then
	}

	m.mu.Lock()
	type idDir struct{ id, dir string }
	snapshot := make([]idDir, 0, len(m.entries))
	for id, e := range m.entries {
		snapshot = append(snapshot, idDir{id, e.dir})
	}
	m.mu.Unlock()
	for _, s := range snapshot {
		metrics.CollectionDiskBytes.WithLabelValues(s.id).Set(float64(dirSize(s.dir)))
		metrics.CollectionWALBytes.WithLabelValues(s.id).Set(float64(walSize(s.dir)))
	}
}

// enforceMaxOpen closes the least-recently-used open collections until the
// open count is back at or below cfg.MaxOpen.
func (m *Manager) enforceMaxOpen() {
	defer panics.Recover("collections: closing over the limit", nil)
	m.evict("closed_lru", func() []*entry {
		over := m.openLRU.Len() - m.cfg.MaxOpen
		if over <= 0 {
			return nil
		}
		victims := make([]*entry, 0, over)
		for el := m.openLRU.Back(); el != nil && len(victims) < over; el = el.Prev() {
			victims = append(victims, el.Value.(*entry))
		}
		return victims
	})
}

// Run sweeps idle collections every interval until ctx is done.
func (m *Manager) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			func() {
				defer panics.Recover("collections: idle sweep", nil)
				m.Sweep()
			}()
		}
	}
}

// Counts returns the total number of collections and how many are open.
func (m *Manager) Counts() (total, open int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries), m.openLRU.Len()
}

func (m *Manager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// CloseAll closes every open collection and releases the root registration.
// Safe to call once; a second call is a no-op.
func (m *Manager) CloseAll() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	ents := make([]*entry, 0, len(m.entries))
	for _, e := range m.entries {
		ents = append(ents, e)
	}
	m.mu.Unlock()
	// What was not added yet is added by the next AddDir of the folder.
	m.bgCancel()
	m.bgWork.Wait()

	var errs []error
	closed := 0
	for _, e := range ents {
		e.life.Lock()
		if e.db != nil {
			if err := e.db.Close(); err != nil {
				errs = append(errs, fmt.Errorf("collections: close %s: %w", e.id, err))
			}
			e.db = nil
			closed++
		}
		e.life.Unlock()
	}
	if closed > 0 {
		metrics.CollectionLifecycleTotal.WithLabelValues("closed_shutdown").Add(float64(closed))
	}
	metrics.Collections.WithLabelValues("open").Set(0)
	metrics.Collections.WithLabelValues("closed").Set(float64(len(ents)))

	registeredRoots.Delete(m.rootKey)
	return errors.Join(errs...)
}

// AddDir adds, updates and removes the files of a folder in collection id (see
// zenith.DB.AddDir). Their passages count towards the document quota.
func (m *Manager) AddDir(ctx context.Context, id, dir string) (zenith.DirReport, error) {
	return m.addReport(id, func(db *zenith.DB, limit zenith.FileOption) (zenith.DirReport, error) {
		return db.AddDir(ctx, dir, limit)
	})
}

// AddURL is AddDir for a git repository or a bucket (see zenith.DB.AddURL,
// which runs git or the cloud's own program with this user's sign-in).
func (m *Manager) AddURL(ctx context.Context, id, address, ref string) (zenith.DirReport, error) {
	return m.addReport(id, func(db *zenith.DB, limit zenith.FileOption) (zenith.DirReport, error) {
		return db.AddURL(ctx, address, limit, zenith.FileRef(ref))
	})
}

// addReport runs add on collection id under the document quota.
func (m *Manager) addReport(id string, add func(db *zenith.DB, limit zenith.FileOption) (zenith.DirReport, error)) (zenith.DirReport, error) {
	e, err := m.acquire(id)
	if err != nil {
		return zenith.DirReport{}, err
	}
	defer m.release(e)

	e.writeMu.Lock()
	defer e.writeMu.Unlock()

	// Marked inexact until written again, as in AddFile.
	meta := e.metaSnapshot()
	oldCount := meta.DocCount
	if err := e.setMeta(func(m *Meta) { m.Dirty = true }); err != nil {
		return zenith.DirReport{}, err
	}
	before := e.db.Count()
	rep, addErr := add(e.db, zenith.FileMaxNew(max(meta.MaxDocs-oldCount, 0)))
	if err := e.setMeta(func(m *Meta) { m.DocCount, m.Dirty = oldCount+e.db.Count()-before, false }); err != nil && addErr == nil {
		return rep, err
	}
	metrics.CollectionDocuments.WithLabelValues(id).Set(float64(e.metaSnapshot().DocCount))
	if errors.Is(addErr, zenith.ErrIndexFull) {
		return rep, ErrQuota
	}
	return rep, addErr
}

// AddDirSearchableFirst is AddDir in two passes: it returns once the folder
// can be searched and adds the sentence vectors in the background, where
// CloseAll stops them. Writes to the collection wait for that second pass.
func (m *Manager) AddDirSearchableFirst(ctx context.Context, id, dir string) (zenith.DirReport, error) {
	rep, err := m.AddDir(zenith.ContextWithoutSentenceVectors(ctx), id, dir)
	if err != nil {
		return rep, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return rep, nil
	}
	m.bgWork.Add(1)
	go func() {
		defer m.bgWork.Done()
		defer panics.Recover("collections: adding sentence vectors", nil)
		if _, err := m.AddDir(m.bg, id, dir); err != nil && m.bg.Err() == nil {
			m.cfg.Log.Warn("collections: sentence vectors not added", "collection", id, "folder", dir, "error", err)
		}
	}()
	return rep, nil
}

// Wait returns once the background work of AddDirSearchableFirst is done.
func (m *Manager) Wait() { m.bgWork.Wait() }

// AddFile adds or replaces a file in collection id (see zenith.DB.AddFile).
// Its passages count towards the collection's document quota; replacing a file
// counts only the difference.
func (m *Manager) AddFile(ctx context.Context, id, path string, opts ...zenith.FileOption) (UpsertResult, error) {
	e, err := m.acquire(id)
	if err != nil {
		return UpsertResult{}, err
	}
	defer m.release(e)

	e.writeMu.Lock()
	defer e.writeMu.Unlock()

	// The count is marked inexact until it is written again, in case of a
	// crash between the two.
	meta := e.metaSnapshot()
	oldCount := meta.DocCount
	if err := e.setMeta(func(m *Meta) { m.Dirty = true }); err != nil {
		return UpsertResult{}, err
	}
	before := e.db.Count()
	n, addErr := e.db.AddFile(ctx, path, append(opts, zenith.FileMaxNew(max(meta.MaxDocs-oldCount, 0)))...)
	grew := e.db.Count() - before
	if err := e.setMeta(func(m *Meta) { m.DocCount, m.Dirty = oldCount+grew, false }); err != nil && addErr == nil {
		return UpsertResult{}, err
	}
	if errors.Is(addErr, zenith.ErrIndexFull) {
		return UpsertResult{}, ErrQuota
	}
	if addErr != nil {
		return UpsertResult{}, addErr
	}

	metrics.CollectionDocuments.WithLabelValues(id).Set(float64(e.metaSnapshot().DocCount))
	metrics.CollectionDocsUpsertedTotal.WithLabelValues(id).Add(float64(n))
	return UpsertResult{Upserted: n, New: max(grew, 0), DocCount: e.metaSnapshot().DocCount}, nil
}
