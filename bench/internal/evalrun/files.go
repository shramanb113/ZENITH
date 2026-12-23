package evalrun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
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
}

// RunFiles indexes every snapshot's files with AddFile and scores each config
// on the ranked file paths.
func RunFiles(ctx context.Context, o FileOptions) (*Report, error) {
	logf := o.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	var configs []config
	for _, name := range o.Configs {
		c, err := parseConfig(strings.TrimSpace(name))
		if err != nil {
			return nil, err
		}
		configs = append(configs, c)
	}
	if len(configs) == 0 {
		return nil, fmt.Errorf("no configs given")
	}
	ids := o.Code.QueryIDs()
	if o.MaxQueries > 0 && len(ids) > o.MaxQueries {
		ids = ids[:o.MaxQueries]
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
	rep := &Report{Dataset: o.Code.Name, Split: o.Code.Split, Model: model}
	opts := Options{Model: o.Model, ModelsDir: o.ModelsDir, Chunking: o.Chunking}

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
				logf("indexing snapshot %s into %s", snap, path)
				files, seconds, size, err := buildFiles(ctx, opts, c, o.Code.Snapshots[snap], path, logf)
				if err != nil {
					return nil, fmt.Errorf("snapshot %s: %w", snap, err)
				}
				ix.paths[snap] = path
				ix.files += files
				ix.seconds += seconds
				ix.bytes += size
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
		res, err := measure(c, ids, o.Code.Queries, o.Code.Qrels, func(id, query string) ([]string, int, error) {
			return searchFiles(ctx, dbs[o.Code.SnapshotOf[id]], c, query)
		})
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

// searchFiles ranks files by their best passage.
func searchFiles(ctx context.Context, db *zenith.DB, c config, query string) ([]string, int, error) {
	var opts []zenith.SearchOption
	if w := c.weightFor(query); w > 0 {
		opts = append(opts, zenith.WithWeights(w, 0, 0))
	}
	var ranked []string
	add := func(attrs zenith.Attrs) {
		if file, ok := attrs["file"].(string); ok {
			ranked = appendNew(ranked, file)
		}
	}
	if c.retrieve {
		pc, err := db.Retrieve(ctx, query, zenith.RetrieveOptions{MaxTokens: 2000}, opts...)
		if err != nil {
			return nil, 0, err
		}
		for _, cit := range pc.Citations {
			attrs, err := db.GetAttrs(cit.ID)
			if err != nil {
				return nil, 0, err
			}
			add(attrs)
		}
		return ranked, pc.Tokens, nil
	}
	rs, err := db.Search(ctx, query, append(opts, zenith.Limit(100), zenith.WithoutRelevance())...)
	if err != nil {
		return nil, 0, err
	}
	for _, r := range rs {
		add(r.Attrs)
	}
	return ranked, 0, nil
}

// buildFiles adds a snapshot's text files in path order to a fresh database.
func buildFiles(ctx context.Context, o Options, c config, root, path string, logf func(string, ...any)) (files int, seconds float64, size int64, err error) {
	old, err := filepath.Glob(path + "*")
	if err != nil {
		return 0, 0, 0, err
	}
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			return 0, 0, 0, err
		}
	}
	c.rerank = false
	db, err := open(o, c, path)
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() {
		if db != nil {
			db.Close()
		}
	}()

	skipped := 0
	start := time.Now()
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
		if _, err := db.AddFile(ctx, p, zenith.FileID(rel), zenith.FileAttrs(zenith.Attrs{"file": rel})); err != nil {
			// A file with nothing to index is normal; anything else is not.
			if strings.Contains(err.Error(), "not indexable") {
				skipped++
				return nil
			}
			return fmt.Errorf("%s: %w", rel, err)
		}
		files++
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}
	seconds = time.Since(start).Seconds()
	if skipped > 0 {
		logf("skipped %d files (empty, over 1 MB, '#' in the name, or nothing to index)", skipped)
	}
	err = db.Close()
	db = nil
	if err != nil {
		return 0, 0, 0, err
	}
	written, err := filepath.Glob(path + "*")
	if err != nil {
		return 0, 0, 0, err
	}
	for _, f := range written {
		st, err := os.Stat(f)
		if err != nil {
			return 0, 0, 0, err
		}
		size += st.Size()
	}
	return files, seconds, size, nil
}
