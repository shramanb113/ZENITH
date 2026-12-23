package evalrun

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/bench/internal/metrics"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Ask is a set of questions put to one corpus.
type Ask struct {
	Name       string
	Answerable bool // the corpus holds the answers
	IDs        []string
	Queries    map[string]string
	Rel        map[string]metrics.Rel                        // judgements, of an answerable set
	Right      func(id string, pc zenith.PromptContext) bool // instead of Rel; may be nil
}

// Corpus is what one index holds and what it is asked. Corpora of one name are
// reported as one, for a set that is indexed once per question.
type Corpus struct {
	Name string
	Docs map[string]string // documents, or
	Dir  string            // a directory of files to add
	Asks []Ask
}

// UnanswerableOptions describes one run.
type UnanswerableOptions struct {
	Corpora    []Corpus
	Thresholds []float64 // EmptyBelow values; 0 means never empty
	WorkDir    string    // corpora are built here
	ModelsDir  string
	Model      string
	Chunking   zenith.ChunkOptions
	Knobs      Knobs
	Log        func(format string, args ...any)

	open func(path string) (corpusDB, error) // tests replace the library
}

type corpusDB interface {
	retriever
	AddBatch(ctx context.Context, docs map[string]string) error
	Close() error
}

type retriever interface {
	Retrieve(ctx context.Context, query string, ro zenith.RetrieveOptions, opts ...zenith.SearchOption) (zenith.PromptContext, error)
}

// Outcome is what Retrieve returned for one query at one threshold.
type Outcome struct {
	Empty            bool
	Passages, Tokens int
	Right            bool // it holds a judged answer
}

// Probe is one query's top relevance and its outcome at every threshold.
type Probe struct {
	ID  string    `json:"id"`
	Top float64   `json:"top"` // best relevance among Retrieve's candidates; 0 without any
	At  []Outcome `json:"at"`
}

// SweepRow is one threshold over one pair.
type SweepRow struct {
	EmptyBelow float64 `json:"empty_below"`
	Empty      float64 `json:"empty"`    // share of queries that returned nothing
	Passages   float64 `json:"passages"` // mean over the queries that returned something
	Tokens     float64 `json:"tokens"`   // likewise
	Right      float64 `json:"right"`    // share of all queries whose context holds a judged answer
}

// Pair is one question set against one corpus.
type Pair struct {
	Corpus     string     `json:"corpus"`
	Questions  string     `json:"questions"`
	Answerable bool       `json:"answerable"`
	Rows       []SweepRow `json:"rows"`
	Probes     []Probe    `json:"probes"`
}

// UnanswerableReport is every pair of one run.
type UnanswerableReport struct {
	Commit  string            `json:"commit,omitempty"`
	Machine string            `json:"machine,omitempty"`
	Config  map[string]string `json:"config,omitempty"`
	Pairs   []Pair            `json:"pairs"`
}

// probeQuery retrieves query at every threshold and finds its top relevance,
// which Retrieve does not report: it is the largest EmptyBelow that still
// returns something.
func probeQuery(ctx context.Context, db retriever, id, query string, right func(zenith.PromptContext) bool, k Knobs, thresholds []float64) (Probe, error) {
	retrieve := func(below float64) (zenith.PromptContext, error) {
		ro := k.retrieveOptions()
		ro.EmptyBelow = below
		if below == 0 {
			ro.EmptyBelow = -1 // 0 would ask the library for its default
		}
		return db.Retrieve(ctx, query, ro)
	}
	p := Probe{ID: id}
	for _, t := range thresholds {
		pc, err := retrieve(t)
		if err != nil {
			return p, err
		}
		o := Outcome{Empty: len(pc.Citations) == 0}
		if !o.Empty {
			o.Passages, o.Tokens = len(pc.Citations), pc.Tokens
			o.Right = right != nil && right(pc)
		}
		p.At = append(p.At, o)
	}

	empty := func(below float64) (bool, error) {
		pc, err := retrieve(below)
		return len(pc.Citations) == 0, err
	}
	if none, err := empty(0); err != nil || none {
		return p, err
	}
	lo, hi := 0.0, 1.0
	if none, err := empty(1); err != nil {
		return p, err
	} else if !none {
		lo = 1
	}
	for hi-lo > 1.0/(1<<16) {
		mid := (lo + hi) / 2
		none, err := empty(mid)
		if err != nil {
			return p, err
		}
		if none {
			hi = mid
		} else {
			lo = mid
		}
	}
	p.Top = lo
	return p, nil
}

func summarize(probes []Probe, thresholds []float64) []SweepRow {
	rows := make([]SweepRow, len(thresholds))
	n := float64(len(probes))
	for i, t := range thresholds {
		var empty, passages, tokens, right int
		for _, p := range probes {
			o := p.At[i]
			if o.Empty {
				empty++
				continue
			}
			passages += o.Passages
			tokens += o.Tokens
			if o.Right {
				right++
			}
		}
		r := SweepRow{EmptyBelow: t, Empty: float64(empty) / n, Right: float64(right) / n}
		if answered := len(probes) - empty; answered > 0 {
			r.Passages = float64(passages) / float64(answered)
			r.Tokens = float64(tokens) / float64(answered)
		}
		rows[i] = r
	}
	return rows
}

// Separation says how far the top relevance tells answerable queries from
// unanswerable ones.
type Separation struct {
	AUC               float64 // chance an answerable query scores above an unanswerable one; ties count half
	Threshold         float64 // the EmptyBelow with the best mean of the two shares below
	AnswerableKept    float64 // share of answerable queries at or above it
	UnanswerableEmpty float64 // share of unanswerable queries below it
}

// Separate finds the best single threshold between the two sets of top scores.
// It is chosen on these very scores, so it flatters itself.
func separate(answerable, unanswerable []float64) Separation {
	a, u := slices.Clone(answerable), slices.Clone(unanswerable)
	slices.Sort(a)
	slices.Sort(u)
	below := func(sorted []float64, t float64) float64 {
		i, _ := slices.BinarySearch(sorted, t)
		return float64(i) / float64(len(sorted))
	}
	var s Separation
	for _, x := range a {
		lower := below(u, x)
		notHigher := below(u, math.Nextafter(x, 2))
		s.AUC += (lower + notHigher) / 2 / float64(len(a))
	}
	// A cut can only matter just above a score that occurs.
	cuts := []float64{0}
	all := slices.Concat(a, u)
	slices.Sort(all)
	all = slices.Compact(all)
	for i, x := range all {
		next := 1.0
		if i+1 < len(all) {
			next = all[i+1]
		}
		cuts = append(cuts, (x+next)/2)
	}
	best := -1.0
	for _, t := range cuts {
		kept, empty := 1-below(a, t), below(u, t)
		if v := kept + empty; v > best {
			best, s.Threshold, s.AnswerableKept, s.UnanswerableEmpty = v, t, kept, empty
		}
	}
	return s
}

// Separate is separate over the pairs of a report.
func Separate(answerable, unanswerable []Pair) Separation {
	tops := func(pairs []Pair) []float64 {
		var out []float64
		for _, p := range pairs {
			for _, q := range p.Probes {
				out = append(out, q.Top)
			}
		}
		return out
	}
	return separate(tops(answerable), tops(unanswerable))
}

// sample takes n ids spread evenly over the list, or all of them when n is 0.
func sample(ids []string, n int) []string {
	if n <= 0 || n >= len(ids) {
		return ids
	}
	out := make([]string, n)
	for i := range out {
		out[i] = ids[i*len(ids)/n]
	}
	return out
}

// Sample is sample for the command.
func Sample(ids []string, n int) []string { return sample(ids, n) }

// LongFactCorpora turns the planted-fact set into one answerable corpus per
// case, and the corpus of the same documents with nothing planted, which the
// caller gives its unanswerable questions.
func LongFactCorpora(set *dataset.LongFact) (planted []Corpus, plain Corpus) {
	plain = Corpus{Name: "longfact", Docs: map[string]string{}}
	for i, n := range set.Notes {
		plain.Docs[fmt.Sprintf("note-%03d", i)] = n
	}
	for name, text := range set.Docs {
		plain.Docs[name] = text
	}
	for _, c := range set.Cases {
		docs := map[string]string{}
		for name, text := range plain.Docs {
			docs[name] = text
		}
		docs[c.Doc] = set.Planted(c)
		right := func(_ string, pc zenith.PromptContext) bool {
			return strings.Contains(oneLine(pc.Text), oneLine(c.Fact))
		}
		planted = append(planted, Corpus{Name: plain.Name, Docs: docs, Asks: []Ask{{
			Name: "longfact", Answerable: true, IDs: []string{c.ID},
			Queries: map[string]string{c.ID: c.Query}, Right: right,
		}}})
	}
	return planted, plain
}

// RunUnanswerable builds each corpus and probes it with its questions.
func RunUnanswerable(ctx context.Context, o UnanswerableOptions) (*UnanswerableReport, error) {
	c, err := parseConfig("retrieve")
	if err != nil {
		return nil, err
	}
	if o.Knobs.EmptyBelow != 0 {
		return nil, fmt.Errorf("-empty-below is what this run sweeps")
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
		openDB = func(path string) (corpusDB, error) {
			db, err := open(opts, c, path)
			if err != nil {
				return nil, err
			}
			return db, nil
		}
	}
	rep := &UnanswerableReport{Config: o.Knobs.record(o.Chunking)}
	for i, corpus := range o.Corpora {
		if err := o.probeCorpus(ctx, rep, i, corpus, openDB, logf); err != nil {
			return nil, fmt.Errorf("corpus %s: %w", corpus.Name, err)
		}
	}
	for i := range rep.Pairs {
		rep.Pairs[i].Rows = summarize(rep.Pairs[i].Probes, o.Thresholds)
	}
	return rep, nil
}

func (o UnanswerableOptions) probeCorpus(ctx context.Context, rep *UnanswerableReport, i int, corpus Corpus,
	openDB func(string) (corpusDB, error), logf func(string, ...any)) (err error) {
	path := ":memory:"
	if o.WorkDir != "" {
		path = fmt.Sprintf("%s/%s-%d.db", o.WorkDir, corpus.Name, i)
		if err := removeIndex(path); err != nil {
			return err
		}
	}
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); err == nil {
			err = cerr
		}
	}()
	if corpus.Dir != "" {
		files, ok := db.(*zenith.DB)
		if !ok {
			return fmt.Errorf("files need the library")
		}
		added, skipped, err := addFiles(ctx, files, corpus.Dir)
		if err != nil {
			return err
		}
		logf("%s: added %d files, skipped %d", corpus.Name, added, skipped)
	} else {
		logf("%s: adding %d documents", corpus.Name, len(corpus.Docs))
		if err := db.AddBatch(ctx, corpus.Docs); err != nil {
			return err
		}
	}
	for _, ask := range corpus.Asks {
		at := slices.IndexFunc(rep.Pairs, func(p Pair) bool { return p.Corpus == corpus.Name && p.Questions == ask.Name })
		if at < 0 {
			at = len(rep.Pairs)
			rep.Pairs = append(rep.Pairs, Pair{Corpus: corpus.Name, Questions: ask.Name, Answerable: ask.Answerable})
		}
		for _, id := range ask.IDs {
			right := func(pc zenith.PromptContext) bool {
				if ask.Right != nil {
					return ask.Right(id, pc)
				}
				return slices.ContainsFunc(pc.Citations, func(c zenith.Citation) bool { return ask.Rel[id][c.Source] > 0 })
			}
			p, err := probeQuery(ctx, db, id, ask.Queries[id], right, o.Knobs, o.Thresholds)
			if err != nil {
				return fmt.Errorf("%s query %s: %w", ask.Name, id, err)
			}
			rep.Pairs[at].Probes = append(rep.Pairs[at].Probes, p)
		}
		logf("%s on %s: %d queries done", ask.Name, corpus.Name, len(ask.IDs))
	}
	return nil
}
