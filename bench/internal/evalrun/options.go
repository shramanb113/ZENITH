package evalrun

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Knobs are the Phase 3 settings of one run. The zero value of each means "as
// shipped". A knob is wired when the library option it sets exists; until then
// check refuses it, so that no run reports a setting nothing read.
type Knobs struct {
	MinRelevance      float64 // RetrieveOptions.MinRelevance; negative keeps every candidate
	MaxPerSource      int     // RetrieveOptions.MaxPerSource; negative is unlimited
	SentenceRelevance int     // leading candidates judged by sentence; 0 = as shipped, -1 = off; not wired
	Group             string  // FuseByDocument: "max" or "sum"; "" = per passage
	GroupFiles        bool    // GroupFiles
	CandidateDocs     bool    // report the distinct documents in Search's candidate list
	Fusion            string  // "" (rrf) or "minmax:A" (WithMinMaxFusion)
	IdentBoost        float64 // WithIdentBoost
	Reranker          string  // cross-encoder id of the rerank config
	RerankDepth       int     // zenith.WithRerankOptions, rerank config
	RerankBlend       float64 // zenith.WithRerankOptions, rerank config
	PathParts         int     // not wired
	Diversity         float64 // RetrieveOptions.Diversity; 1 turns MMR off
	DupThreshold      float64 // RetrieveOptions.DuplicateThreshold; negative keeps every passage
	PassageWords      int     // RetrieveOptions.PassageWords; negative keeps whole passages
	MaxTokens         int     // RetrieveOptions.MaxTokens; 0 = 2000
	Candidates        int     // RetrieveOptions.Candidates
	RelativeFloor     float64 // RetrieveOptions.RelativeFloor; negative is off
	EmptyBelow        float64 // RetrieveOptions.EmptyBelow; read only with RelativeFloor
	FloorFrom         float64 // RetrieveOptions.FloorFrom; 0 = as shipped, negative = floor always
	SentenceTrim      int     // RetrieveOptions.SentenceTrim; 0 = as shipped, negative = off
	SentenceRank      int     // RetrieveOptions.SentenceRank; 0 = as shipped, negative = off
	MaxSentences      int     // RetrieveOptions.MaxSentences; 0 = as shipped
	FileTerms         float64 // RetrieveOptions.FileTerms; 0 = off
	TailWords         int     // RetrieveOptions.TailWords; 0 = the default of 60, negative = off
}

// BindKnobs adds one flag per knob to fs, filling k when fs is parsed.
func BindKnobs(fs *flag.FlagSet, k *Knobs) {
	fs.Float64Var(&k.MinRelevance, "min-relevance", 0, "Retrieve's relevance floor (0 = as shipped, negative = none)")
	fs.IntVar(&k.MaxPerSource, "max-per-source", 0, "passages Retrieve keeps per source (0 = as shipped, negative = unlimited)")
	fs.Float64Var(&k.RelativeFloor, "relative-floor", 0, "Retrieve keeps passages within this share of the best relevance (0 = as shipped, negative = off)")
	fs.Float64Var(&k.EmptyBelow, "empty-below", 0, "Retrieve's relative floor returns nothing when the best relevance is below this (0 = as shipped, negative = never)")
	fs.Float64Var(&k.FloorFrom, "floor-from", 0, "Retrieve's relative floor applies only from this best relevance (0 = as shipped, negative = always)")
	fs.IntVar(&k.SentenceTrim, "sentence-trim", 0, "Retrieve reads this many sources by sentence to cut them (0 = as shipped, negative = off)")
	fs.IntVar(&k.SentenceRank, "sentence-rank", 0, "Retrieve reorders this many leading candidates by their best sentence (0 = as shipped, negative = off)")
	fs.IntVar(&k.MaxSentences, "max-sentences", 0, "sentences Retrieve embeds per query for -sentence-rank and -sentence-trim (0 = as shipped)")
	fs.IntVar(&k.SentenceRelevance, "sentence-relevance", 0, "leading candidates judged by their best sentence (0 = as shipped, -1 = off)")
	fs.Func("group", "fuse evidence per document, with the keyword score max (best part) or sum (BM25 of the parts)", func(s string) error {
		if s != "max" && s != "sum" {
			return fmt.Errorf("want max or sum")
		}
		k.Group = s
		return nil
	})
	fs.BoolVar(&k.GroupFiles, "group-files", false, "fuse evidence per document and per file (keyword score max unless -group sum)")
	fs.BoolVar(&k.CandidateDocs, "candidate-docs", false, "report the mean number of distinct documents in Search's candidate list")
	fs.Func("fusion", "rrf (as shipped) or minmax:A", func(s string) error {
		if s == "rrf" {
			k.Fusion = ""
			return nil
		}
		if _, ok := minMaxAlpha(s); !ok {
			return fmt.Errorf("want rrf or minmax:<0 to 1>")
		}
		k.Fusion = s
		return nil
	})
	fs.Float64Var(&k.IdentBoost, "ident-boost", 0, "RRF weight of exact identifier matches (0 = as shipped, off)")
	fs.StringVar(&k.Reranker, "reranker", "", "cross-encoder of the rerank config (default: as shipped)")
	fs.IntVar(&k.RerankDepth, "rerank-depth", 0, "candidates the reranker reads (0 = as shipped)")
	fs.Float64Var(&k.RerankBlend, "rerank-blend", 0, "weight of the reranker's rank (0 = as shipped)")
	fs.IntVar(&k.PathParts, "path-parts", 0, "path components embedded with a file passage (0 = as shipped, -1 = no path)")
	fs.Float64Var(&k.Diversity, "diversity", 0, "Retrieve's MMR lambda (0 = as shipped, 1 = off)")
	fs.Float64Var(&k.DupThreshold, "dup-threshold", 0, "Retrieve's near-duplicate threshold (0 = as shipped, negative = off)")
	fs.IntVar(&k.PassageWords, "passage-words", 0, "words Retrieve keeps of a passage (0 = as shipped, negative = all)")
	fs.IntVar(&k.MaxTokens, "max-tokens", 0, "Retrieve's token budget (0 = 2000)")
	fs.IntVar(&k.Candidates, "candidates", 0, "search hits Retrieve considers (0 = as shipped)")
	fs.Float64Var(&k.FileTerms, "file-terms", 0, "weight of Retrieve's list of files holding the query's rare words (0 = off)")
	fs.IntVar(&k.TailWords, "tail-words", 0, "words Retrieve keeps of each passage after the third, within the tokens it would have used (0 = the default of 60, -1 = off)")
}

// minMaxAlpha reads the alpha of -fusion minmax:A.
func minMaxAlpha(s string) (float64, bool) {
	a, ok := strings.CutPrefix(s, "minmax:")
	if !ok {
		return 0, false
	}
	alpha, err := strconv.ParseFloat(a, 64)
	return alpha, err == nil && alpha >= 0 && alpha <= 1
}

// ParseOptions reads the knob flags from args.
func ParseOptions(args []string) (Knobs, error) {
	var k Knobs
	fs := flag.NewFlagSet("knobs", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	BindKnobs(fs, &k)
	err := fs.Parse(args)
	return k, err
}

// check refuses a knob that would have no effect on this run.
func (k Knobs) check(configs []config) error {
	for _, u := range []struct {
		flag string
		set  bool
	}{
		{"-sentence-relevance", k.SentenceRelevance != 0},
		{"-path-parts", k.PathParts != 0},
	} {
		if u.set {
			return fmt.Errorf("%s is not wired yet: the library has no such option", u.flag)
		}
	}
	if k.MinRelevance != 0 && !slices.ContainsFunc(configs, func(c config) bool { return c.retrieve }) {
		return fmt.Errorf("-min-relevance needs the retrieve or longfact config")
	}
	if k.FileTerms > 0 && k.MaxPerSource != 0 && k.MaxPerSource != 1 {
		return fmt.Errorf("-file-terms is read only with one passage per source: drop -max-per-source")
	}
	if k.MaxPerSource != 0 && !slices.ContainsFunc(configs, func(c config) bool { return c.retrieve }) {
		return fmt.Errorf("-max-per-source needs the retrieve or longfact config")
	}
	for _, u := range []struct {
		flag string
		set  bool
	}{
		{"-diversity", k.Diversity != 0},
		{"-dup-threshold", k.DupThreshold != 0},
		{"-passage-words", k.PassageWords != 0},
		{"-max-tokens", k.MaxTokens != 0},
		{"-candidates", k.Candidates != 0},
		{"-relative-floor", k.RelativeFloor != 0},
		{"-empty-below", k.EmptyBelow != 0},
		{"-floor-from", k.FloorFrom != 0},
		{"-sentence-trim", k.SentenceTrim != 0},
		{"-sentence-rank", k.SentenceRank != 0},
		{"-max-sentences", k.MaxSentences != 0},
		{"-file-terms", k.FileTerms != 0},
		{"-tail-words", k.TailWords != 0},
	} {
		if u.set && !slices.ContainsFunc(configs, func(c config) bool { return c.retrieve }) {
			return fmt.Errorf("%s needs the retrieve or longfact config", u.flag)
		}
	}
	// The library's relative floor is off when -relative-floor is negative, or
	// when -min-relevance is set without it.
	if k.EmptyBelow != 0 && (k.RelativeFloor < 0 || k.RelativeFloor == 0 && k.MinRelevance != 0) {
		return fmt.Errorf("-empty-below is read only with the relative floor, which these flags switch off")
	}
	if k.Fusion != "" && slices.ContainsFunc(configs, func(c config) bool { return c.vector != 0 }) {
		return fmt.Errorf("-fusion ignores the vector weight, which the dense, hybrid-wN and q-wN configs set")
	}
	if k.CandidateDocs && !slices.ContainsFunc(configs, func(c config) bool { return !c.retrieve }) {
		return fmt.Errorf("-candidate-docs needs a Search config")
	}
	for _, u := range []struct {
		flag string
		set  bool
	}{
		{"-reranker", k.Reranker != ""},
		{"-rerank-depth", k.RerankDepth != 0},
		{"-rerank-blend", k.RerankBlend != 0},
	} {
		if u.set && !slices.ContainsFunc(configs, func(c config) bool { return c.rerank }) {
			return fmt.Errorf("%s needs the rerank config", u.flag)
		}
	}
	return nil
}

// record lists every setting that differs from what ships, by flag name.
func (k Knobs) record(c zenith.ChunkOptions) map[string]string {
	m := map[string]string{}
	add := func(name string, set bool, value any) {
		if set {
			m[name] = fmt.Sprint(value)
		}
	}
	add("min-relevance", k.MinRelevance != 0, k.MinRelevance)
	add("max-per-source", k.MaxPerSource != 0, k.MaxPerSource)
	add("sentence-relevance", k.SentenceRelevance != 0, k.SentenceRelevance)
	add("sentence-trim", k.SentenceTrim != 0, k.SentenceTrim)
	add("group", k.Group != "", k.Group)
	add("group-files", k.GroupFiles, true)
	add("fusion", k.Fusion != "", k.Fusion)
	add("ident-boost", k.IdentBoost != 0, k.IdentBoost)
	add("reranker", k.Reranker != "", k.Reranker)
	add("rerank-depth", k.RerankDepth != 0, k.RerankDepth)
	add("rerank-blend", k.RerankBlend != 0, k.RerankBlend)
	add("path-parts", k.PathParts != 0, k.PathParts)
	add("diversity", k.Diversity != 0, k.Diversity)
	add("dup-threshold", k.DupThreshold != 0, k.DupThreshold)
	add("passage-words", k.PassageWords != 0, k.PassageWords)
	add("max-tokens", k.MaxTokens != 0, k.MaxTokens)
	add("candidates", k.Candidates != 0, k.Candidates)
	add("relative-floor", k.RelativeFloor != 0, k.RelativeFloor)
	add("empty-below", k.EmptyBelow != 0, k.EmptyBelow)
	add("floor-from", k.FloorFrom != 0, k.FloorFrom)
	add("sentence-trim", k.SentenceTrim != 0, k.SentenceTrim)
	add("sentence-rank", k.SentenceRank != 0, k.SentenceRank)
	add("max-sentences", k.MaxSentences != 0, k.MaxSentences)
	add("file-terms", k.FileTerms != 0, k.FileTerms)
	add("tail-words", k.TailWords != 0, k.TailWords)
	add("chunk-tokens", c.MaxTokens != 0, c.MaxTokens)
	add("window", c.Window != 0, c.Window)
	add("whole", c.Disabled, true)
	return m
}

// searchOptions are the options every query of a run passes to the library.
func (k Knobs) searchOptions() []zenith.SearchOption {
	var opts []zenith.SearchOption
	switch k.Group {
	case "max":
		opts = append(opts, zenith.FuseByDocument(zenith.KeywordBest))
	case "sum":
		opts = append(opts, zenith.FuseByDocument(zenith.KeywordSum))
	}
	if alpha, ok := minMaxAlpha(k.Fusion); ok {
		opts = append(opts, zenith.WithMinMaxFusion(alpha))
	}
	if k.GroupFiles {
		opts = append(opts, zenith.GroupFiles())
	}
	if k.IdentBoost != 0 {
		opts = append(opts, zenith.WithIdentBoost(k.IdentBoost))
	}
	return opts
}

func (k Knobs) retrieveOptions() zenith.RetrieveOptions {
	maxTokens := k.MaxTokens
	if maxTokens == 0 {
		maxTokens = 2000
	}
	return zenith.RetrieveOptions{MaxTokens: maxTokens, MinRelevance: k.MinRelevance, MaxPerSource: k.MaxPerSource,
		Diversity: k.Diversity, DuplicateThreshold: k.DupThreshold, PassageWords: k.PassageWords, Candidates: k.Candidates,
		RelativeFloor: k.RelativeFloor, EmptyBelow: k.EmptyBelow, FloorFrom: k.FloorFrom, SentenceTrim: k.SentenceTrim,
		SentenceRank: k.SentenceRank, MaxSentences: k.MaxSentences,
		FileTerms: k.FileTerms, TailWords: k.TailWords}
}
