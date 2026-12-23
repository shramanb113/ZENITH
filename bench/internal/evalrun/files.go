package evalrun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// textExts are the text types the library's directory indexer reads.
var textExts = []string{
	".txt", ".md", ".log", ".csv", ".json", ".yaml", ".yml", ".go",
	".py", ".ts", ".js", ".jsx", ".tsx", ".rs", ".java", ".c", ".cpp", ".h", ".html", ".htm",
}

// maxFileBytes skips generated and data files that are not source anyone reads.
const maxFileBytes = 1 << 20

// FileOptions describes one run over a code collection.
type FileOptions struct {
	Code       *dataset.Code
	WorkDir    string
	ModelsDir  string
	Model      string
	Configs    []string
	MaxQueries int
	Log        func(format string, args ...any)
	Chunking   zenith.ChunkOptions // as Options.Chunking
	Knobs      Knobs               // as Options.Knobs
	Queries    []string            // as Options.Queries
	Reuse      bool                // as Options.Reuse
	Commit     string              // as Options.Commit
}

// RunFiles indexes every snapshot's files with AddFile and scores each config
// on the ranked file paths.
func RunFiles(ctx context.Context, o FileOptions) (*Report, error) {
	logf := o.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	configs, err := parseConfigs(o.Configs, o.Knobs)
	if err != nil {
		return nil, err
	}
	ids, recorded, err := selectQueries(o.Code.QueryIDs(), o.Queries, o.MaxQueries)
	if err != nil {
		return nil, err
	}
	var snapshots []string
	for _, id := range ids {
		snapshots = appendNew(snapshots, o.Code.SnapshotOf[id])
	}
	slices.Sort(snapshots)

	model := o.Model
	if model == "" {
		model = "bundled default"
	}
	rep := &Report{Dataset: o.Code.Name, Split: o.Code.Split, Model: model,
		Config: o.Knobs.record(o.Chunking), Queries: recorded}
	opts := Options{Model: o.Model, ModelsDir: o.ModelsDir, Chunking: o.Chunking, Knobs: o.Knobs, Commit: o.Commit}

	type built struct {
		paths   map[string]string // snapshot -> database
		seconds float64
		bytes   int64
		files   int
	}
	indexes := map[bool]*built{} // keyed by keyword-only
	for _, c := range configs {
		ix := indexes[c.bm25]
		if ix == nil {
			ix = &built{paths: map[string]string{}}
			for _, snap := range snapshots {
				kind := "semantic"
				if c.bm25 {
					kind = "bm25"
				}
				path := filepath.Join(o.WorkDir, fmt.Sprintf("%s-%s-%s.db", o.Code.Name, snap, kind))
				input, err := hashSnapshot(o.Code.Snapshots[snap])
				if err != nil {
					return nil, fmt.Errorf("snapshot %s: %w", snap, err)
				}
				key, known := keyFor(opts, c, input)
				s, same := cached(path, key)
				if o.Reuse && known && same {
					logf("reusing %s", path)
				} else {
					if o.Reuse && !known {
						logf("the code or model behind an index cannot be told (uncommitted changes?), so it is rebuilt")
					}
					logf("indexing snapshot %s into %s", snap, path)
					s = stamp{Key: key}
					if s.Docs, s.Seconds, s.Files, err = buildFiles(ctx, opts, c, o.Code.Snapshots[snap], path, logf); err != nil {
						return nil, fmt.Errorf("snapshot %s: %w", snap, err)
					}
					if known {
						if err := writeStamp(path, s); err != nil {
							return nil, err
						}
					}
				}
				ix.paths[snap] = path
				ix.files += s.Docs
				ix.seconds += s.Seconds
				ix.bytes += total(s.Files)
			}
			indexes[c.bm25] = ix
		}
		rep.Docs = ix.files

		dbs := map[string]*zenith.DB{}
		closeAll := func() error {
			var errs []error
			for _, db := range dbs {
				errs = append(errs, db.Close())
			}
			return errors.Join(errs...)
		}
		for snap, path := range ix.paths {
			db, err := open(opts, c, path)
			if err != nil {
				closeAll()
				return nil, err
			}
			dbs[snap] = db
		}
		var reference func(id, query string) ([]string, error)
		if c.retrieve {
			plain := c
			plain.retrieve = false
			reference = func(id, query string) ([]string, error) {
				ranked, _, err := searchFiles(ctx, dbs[o.Code.SnapshotOf[id]], plain, o.Knobs, query)
				return ranked, err
			}
		}
		res, err := measure(c, ids, o.Code.Queries, o.Code.Qrels, func(id, query string) ([]string, int, error) {
			return searchFiles(ctx, dbs[o.Code.SnapshotOf[id]], c, o.Knobs, query)
		}, reference)
		if err == nil && o.Knobs.CandidateDocs && !c.retrieve {
			res.CandidateDocs, err = meanDocs(ids, func(id string) (int, error) {
				query := o.Code.Queries[id]
				rs, err := dbs[o.Code.SnapshotOf[id]].Search(ctx, query, candidateOptions(c, o.Knobs, query)...)
				return len(rankedFiles(rs)), err
			})
		}
		if cerr := closeAll(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, fmt.Errorf("config %s: %w", c.name, err)
		}
		res.IndexSeconds, res.Bytes = ix.seconds, ix.bytes
		logf("%-12s nDCG@10 %.4f  Recall@10 %.4f  p50 %.1fms", c.name, res.Mean[NDCG10], res.Mean[Recall10], res.P50)
		rep.Results = append(rep.Results, res)
	}
	return rep, nil
}

// citationFiles lists the files cited, in the order first cited.
func citationFiles(citations []zenith.Citation) []string {
	var files []string
	for _, cit := range citations {
		if file, ok := cit.Attrs["file"].(string); ok {
			files = appendNew(files, file)
		}
	}
	return files
}

// searchFiles ranks files by their best passage.
func searchFiles(ctx context.Context, db *zenith.DB, c config, k Knobs, query string) ([]string, int, error) {
	opts := k.searchOptions()
	if w := c.weightFor(query); w > 0 {
		opts = append(opts, zenith.WithWeights(w, 0, 0))
	}
	if c.retrieve {
		pc, err := db.Retrieve(ctx, query, k.retrieveOptions(), opts...)
		if err != nil {
			return nil, 0, err
		}
		return citationFiles(pc.Citations), pc.Tokens, nil
	}
	rs, err := db.Search(ctx, query, append(opts, zenith.Limit(100), zenith.WithoutRelevance())...)
	if err != nil {
		return nil, 0, err
	}
	return rankedFiles(rs), 0, nil
}

// rankedFiles lists the files of search results, in the order first seen.
func rankedFiles(rs []zenith.Result) []string {
	var files []string
	for _, r := range rs {
		if file, ok := r.Attrs["file"].(string); ok {
			files = appendNew(files, file)
		}
	}
	return files
}

type snapshotFile struct{ path, rel string }

// snapshotFiles lists, in path order, the files of a snapshot that are indexed,
// and how many are passed over for their size or name.
func snapshotFiles(root string) (files []snapshotFile, skipped int, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == ".git" || n == "vendor" || n == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !slices.Contains(textExts, strings.ToLower(filepath.Ext(p))) {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if strings.Contains(rel, "#") || info.Size() > maxFileBytes || info.Size() == 0 {
			skipped++
			return nil
		}
		files = append(files, snapshotFile{path: p, rel: rel})
		return nil
	})
	return files, skipped, err
}

// addFiles adds a snapshot's files to db.
func addFiles(ctx context.Context, db *zenith.DB, root string) (added, skipped int, err error) {
	files, skipped, err := snapshotFiles(root)
	if err != nil {
		return 0, 0, err
	}
	for _, f := range files {
		if _, err := db.AddFile(ctx, f.path, zenith.FileID(f.rel), zenith.FileAttrs(zenith.Attrs{"file": f.rel})); err != nil {
			// A file with nothing to index is normal; anything else is not.
			if strings.Contains(err.Error(), "not indexable") {
				skipped++
				continue
			}
			return 0, 0, fmt.Errorf("%s: %w", f.rel, err)
		}
		added++
	}
	return added, skipped, nil
}

// buildFiles adds a snapshot's text files in path order to a fresh database.
func buildFiles(ctx context.Context, o Options, c config, root, path string, logf func(string, ...any)) (files int, seconds float64, written map[string]int64, err error) {
	if err := removeIndex(path); err != nil {
		return 0, 0, nil, err
	}
	c.rerank = false
	db, err := open(o, c, path)
	if err != nil {
		return 0, 0, nil, err
	}
	start := time.Now()
	files, skipped, err := addFiles(ctx, db, root)
	seconds = time.Since(start).Seconds()
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, 0, nil, err
	}
	if skipped > 0 {
		logf("skipped %d files (empty, over 1 MB, '#' in the name, or nothing to index)", skipped)
	}
	written, err = indexFiles(path)
	return files, seconds, written, err
}
