package evalrun

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/bench/internal/metrics"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Found is the longfact metric: 1 when the planted fact is in the context
// Retrieve returned.
const Found = "found"

// LongFactOptions describes one run over the planted-fact set.
type LongFactOptions struct {
	Set       *dataset.LongFact
	ModelsDir string
	Model     string
	Chunking  zenith.ChunkOptions
	Knobs     Knobs
	Log       func(format string, args ...any)

	open func() (longFactDB, error) // tests replace the library
}

// longFactDB is what the run asks of a database.
type longFactDB interface {
	Add(ctx context.Context, id, text string) error
	AddBatch(ctx context.Context, docs map[string]string) error
	Retrieve(ctx context.Context, query string, ro zenith.RetrieveOptions, opts ...zenith.SearchOption) (zenith.PromptContext, error)
	Close() error
}

// RunLongFact asks for each planted fact with shipped Retrieve, against an
// in-memory index holding the documents, that one fact planted, and the notes.
// The report's "found" mean times the number of cases is the score.
func RunLongFact(ctx context.Context, o LongFactOptions) (*Report, error) {
	c, err := parseConfig("longfact")
	if err != nil {
		return nil, err
	}
	if err := o.Knobs.check([]config{c}); err != nil {
		return nil, err
	}
	logf := o.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	openDB := o.open
	if openDB == nil {
		opts := Options{Model: o.Model, ModelsDir: o.ModelsDir, Chunking: o.Chunking}
		openDB = func() (longFactDB, error) {
			db, err := open(opts, c, ":memory:")
			if err != nil {
				return nil, err
			}
			return db, nil
		}
	}
	model := o.Model
	if model == "" {
		model = "bundled default"
	}
	rep := &Report{Dataset: o.Set.Name, Split: "all", Docs: len(o.Set.Docs) + len(o.Set.Notes), Model: model,
		Config: o.Knobs.record(o.Chunking)}
	res := ConfigResult{Name: c.name, Label: c.label, Mean: map[string]float64{}, PerQuery: map[string][]float64{}}
	n := float64(len(o.Set.Cases))
	var lat []time.Duration
	for _, lc := range o.Set.Cases {
		pc, seconds, took, err := askCase(ctx, o, openDB, lc)
		if err != nil {
			return nil, fmt.Errorf("case %s: %w", lc.ID, err)
		}
		found := 0.0
		// A passage may break the sentence over lines.
		if strings.Contains(oneLine(pc.Text), oneLine(lc.Fact)) {
			found = 1
		}
		logf("%-14s found: %v", lc.ID, found == 1)
		res.QueryIDs = append(res.QueryIDs, lc.ID)
		res.PerQuery[Found] = append(res.PerQuery[Found], found)
		res.Mean[Found] += found
		res.Tokens += float64(pc.Tokens)
		res.IndexSeconds += seconds
		lat = append(lat, took)
	}
	// Divided once, so that whole scores come out exact.
	res.Mean[Found] /= n
	res.Tokens /= n
	p50, p95, p99 := metrics.Percentiles(lat)
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	res.P50, res.P95, res.P99 = ms(p50), ms(p95), ms(p99)
	rep.Results = []ConfigResult{res}
	return rep, nil
}

// askCase indexes one case and retrieves its question.
func askCase(ctx context.Context, o LongFactOptions, openDB func() (longFactDB, error), lc dataset.LongCase) (pc zenith.PromptContext, indexSeconds float64, took time.Duration, err error) {
	db, err := openDB()
	if err != nil {
		return pc, 0, 0, err
	}
	defer func() {
		if cerr := db.Close(); err == nil {
			err = cerr
		}
	}()
	notes := map[string]string{}
	for i, n := range o.Set.Notes {
		notes[fmt.Sprintf("note-%03d", i)] = n
	}
	start := time.Now()
	if err := db.AddBatch(ctx, notes); err != nil {
		return pc, 0, 0, err
	}
	// One at a time and in name order, so that builds repeat.
	for _, name := range slices.Sorted(maps.Keys(o.Set.Docs)) {
		text := o.Set.Docs[name]
		if name == lc.Doc {
			text = o.Set.Planted(lc)
		}
		if err := db.Add(ctx, name, text); err != nil {
			return pc, 0, 0, err
		}
	}
	indexSeconds = time.Since(start).Seconds()
	start = time.Now()
	pc, err = db.Retrieve(ctx, lc.Query, o.Knobs.retrieveOptions(), o.Knobs.searchOptions()...)
	return pc, indexSeconds, time.Since(start), err
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
