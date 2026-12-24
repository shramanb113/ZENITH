// Package reconcile makes an index converge to the files on disk.
//
// Indexing adds and updates documents, but nothing in it notices a file that
// was deleted or moved away, so its documents would stay searchable forever.
// Sweep finds the documents whose source file is gone and removes them.
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// Store is the part of an index a sweep needs.
type Store interface {
	// IDs lists the ids that start with prefix.
	IDs(prefix string) []string
	// RemoveBatch deletes every id or none of them.
	RemoveBatch(ctx context.Context, ids []string) error
}

// Result says what a sweep found.
type Result struct {
	Checked     int      // documents under the root that were examined
	GoneSources []string // files that no longer exist
	RemovedDocs int      // documents removed on their account
}

// SourceOf returns the file a document was made from. A plain file is stored
// under its own path; a PDF or image is stored as one document per chunk,
// "<path>#p3#c1". File names may themselves contain '#', so the suffix is
// peeled off one '#' at a time until a path that exists is found. When none
// exists the longest candidate that is not a chunk suffix is the source that
// has gone: the id up to its first chunk marker ("#p<digits>" or "#ocr").
func SourceOf(id string, exists func(string) bool) (source string, found bool) {
	cand := id
	for {
		if exists(cand) {
			return cand, true
		}
		i := strings.LastIndex(cand, "#")
		if i <= 0 {
			break
		}
		cand = cand[:i]
	}
	return missingSource(id), false
}

// missingSource names the vanished file for reporting: the id with its chunk
// suffix removed.
func missingSource(id string) string {
	if ref, ok := chunkid.Parse(id); ok {
		return ref.Doc
	}
	return id
}

// Sweep removes every document under root whose source file no longer exists,
// or is one that indexing root now leaves out (hidden, a dependency folder, or
// named by a .gitignore; see crawler.Ignorer).
// exists reports whether a path is present on disk. Documents outside root
// (including ids that are not paths) are never touched, and neither is
// anything when the root is empty or the filesystem root, since either would
// match nearly everything. All of one sweep's removals are a single batch.
func Sweep(ctx context.Context, st Store, root string, exists func(string) bool) (Result, error) {
	var res Result
	if strings.TrimSpace(root) == "" {
		return res, errors.New("reconcile: empty root")
	}
	root = filepath.Clean(root)
	if root == string(filepath.Separator) || root == filepath.VolumeName(root)+string(filepath.Separator) || root == "." {
		return res, fmt.Errorf("reconcile: refusing to sweep %q", root)
	}
	// "/docs" must not claim "/docs2/x": only paths below root+separator.
	// Ids use the path separator the OS gave them, so match both spellings.
	prefix := root + string(filepath.Separator)
	candidates := st.IDs(prefix)
	if alt := filepath.ToSlash(prefix); alt != prefix {
		candidates = append(candidates, st.IDs(alt)...)
	}

	seen := map[string]bool{}
	ids := candidates[:0:0]
	for _, id := range candidates {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	ignore := crawler.NewIgnorer(root)
	// A store that knows what was asked to be indexed keeps what a folder below
	// root holds: leaving it out of this walk says nothing about it.
	below := strings.TrimSuffix(filepath.ToSlash(root), "/") + "/"
	rooted, _ := st.(interface{ IndexedRoot(id string) string })
	var check []string
	kept := 0
	for _, id := range ids {
		if rooted != nil && strings.HasPrefix(filepath.ToSlash(rooted.IndexedRoot(id)), below) {
			if _, found := SourceOf(id, exists); found {
				kept++
				continue
			}
		}
		check = append(check, id)
	}
	res, err := removeVanished(ctx, st, check, func(p string) bool {
		return exists(p) && !ignore.Excludes(filepath.FromSlash(p))
	})
	res.Checked += kept
	return res, err
}

// removeVanished checks the source file of every id and removes, as one batch,
// the documents whose file is gone.
func removeVanished(ctx context.Context, st Store, ids []string, exists func(string) bool) (Result, error) {
	var res Result
	cache := map[string]bool{}
	cached := func(p string) bool {
		if v, ok := cache[p]; ok {
			return v
		}
		v := exists(p)
		cache[p] = v
		return v
	}
	gone := map[string]bool{}
	var remove []string
	for _, id := range ids {
		res.Checked++
		if src, found := SourceOf(id, cached); !found {
			gone[src] = true
			remove = append(remove, id)
		}
	}
	for s := range gone {
		res.GoneSources = append(res.GoneSources, s)
	}
	sort.Strings(res.GoneSources)
	if len(remove) == 0 {
		return res, nil
	}
	if err := st.RemoveBatch(ctx, remove); err != nil {
		return res, fmt.Errorf("reconcile: remove documents of vanished files: %w", err)
	}
	res.RemovedDocs = len(remove)
	return res, nil
}

// IndexedSources returns the set of existing files under root that have at
// least one document in the index. A skip-if-unchanged cache can only be
// trusted for files in this set: a file whose documents were removed must be
// indexed again even when its content hash has not changed.
func IndexedSources(st Store, root string, exists func(string) bool) map[string]bool {
	out := map[string]bool{}
	root = filepath.Clean(root)
	prefix := root + string(filepath.Separator)
	ids := st.IDs(prefix)
	if alt := filepath.ToSlash(prefix); alt != prefix {
		ids = append(ids, st.IDs(alt)...)
	}
	for _, id := range ids {
		if src, found := SourceOf(id, exists); found {
			out[src] = true
		}
	}
	return out
}

// isPathID reports whether id looks like an absolute file path (possibly with a
// chunk suffix). Other ids belong to callers who index documents by their own
// names, and have no file to go missing. A path must also end in a file
// extension: "/api/v1/users" is a name somebody chose, not a deleted file.
func isPathID(id string) bool {
	src := missingSource(id)
	return (filepath.IsAbs(src) || strings.HasPrefix(src, "/")) && filepath.Ext(src) != ""
}

// Gone reports whether id belongs to a file that no longer exists: exactly the
// documents SweepAll would remove. Ids that are not paths are never gone.
func Gone(id string, exists func(string) bool) bool {
	if !isPathID(id) {
		return false
	}
	_, found := SourceOf(id, exists)
	return !found
}

// SweepAll is Sweep over the whole index: every document whose id is a file
// path and whose file no longer exists is removed. Ids that are not paths are
// never touched.
func SweepAll(ctx context.Context, st Store, exists func(string) bool) (Result, error) {
	var ids []string
	for _, id := range st.IDs("") {
		if isPathID(id) {
			ids = append(ids, id)
		}
	}
	return removeVanished(ctx, st, ids, exists)
}

// Source is one file the index holds documents for.
type Source struct {
	Path   string
	Docs   int  // how many documents (chunks) it accounts for
	Exists bool // whether the file is still on disk
}

// Sources lists the files behind the documents under prefix ("" for all),
// sorted by path, with how many documents each accounts for and whether it
// still exists. Ids that are not paths are skipped.
func Sources(st Store, prefix string, exists func(string) bool) []Source {
	counts := map[string]*Source{}
	for _, id := range st.IDs(prefix) {
		if !isPathID(id) {
			continue
		}
		src, found := SourceOf(id, exists)
		s := counts[src]
		if s == nil {
			s = &Source{Path: src, Exists: found}
			counts[src] = s
		}
		s.Docs++
	}
	out := make([]Source, 0, len(counts))
	for _, s := range counts {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
