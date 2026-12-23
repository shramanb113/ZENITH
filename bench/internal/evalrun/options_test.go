package evalrun

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
)

func TestParseOptions_Defaults(t *testing.T) {
	k, err := ParseOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if k != (Knobs{}) {
		t.Errorf("knobs = %+v, want all zero (as shipped)", k)
	}
	if got := k.record(Options{}.Chunking); len(got) != 0 {
		t.Errorf("recorded = %v, want nothing", got)
	}
	if err := k.check([]config{{name: "hybrid"}}); err != nil {
		t.Errorf("defaults refused: %v", err)
	}
	ro := k.retrieveOptions()
	if ro.MaxTokens != 2000 || ro.MinRelevance != 0 {
		t.Errorf("retrieve options = %+v", ro)
	}
}

func TestParseOptions_Flags(t *testing.T) {
	k, err := ParseOptions(strings.Fields("-min-relevance 0.2 -max-per-source 2 -sentence-relevance 8 -group-files " +
		"-fusion minmax:0.5 -ident-boost 1.5 -reranker some-id -rerank-depth 20 -rerank-blend 2 -path-parts 1"))
	if err != nil {
		t.Fatal(err)
	}
	want := Knobs{MinRelevance: 0.2, MaxPerSource: 2, SentenceRelevance: 8, GroupFiles: true, Fusion: "minmax:0.5",
		IdentBoost: 1.5, Reranker: "some-id", RerankDepth: 20, RerankBlend: 2, PathParts: 1}
	if k != want {
		t.Errorf("knobs = %+v, want %+v", k, want)
	}
	rec := k.record(Options{}.Chunking)
	if len(rec) != 10 || rec["min-relevance"] != "0.2" || rec["fusion"] != "minmax:0.5" || rec["group-files"] != "true" || rec["sentence-relevance"] != "8" {
		t.Errorf("recorded = %v", rec)
	}
	for _, bad := range []string{"-fusion nope", "-fusion minmax:x", "-fusion minmax:", "-fusion minmax:2", "-fusion minmax:NaN"} {
		if _, err := ParseOptions(strings.Fields(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	// "rrf" is what ships, so it is not a change.
	if k, err := ParseOptions([]string{"-fusion", "rrf"}); err != nil || k != (Knobs{}) {
		t.Errorf("-fusion rrf = %+v, %v", k, err)
	}
}

// Each lossy step of Retrieve can be switched off on its own.
func TestKnobs_RetrieveSteps(t *testing.T) {
	k, err := ParseOptions(strings.Fields("-diversity 1 -dup-threshold -1 -passage-words -1 -max-tokens 100000 -candidates 100"))
	if err != nil {
		t.Fatal(err)
	}
	ro := k.retrieveOptions()
	if ro.Diversity != 1 || ro.DuplicateThreshold != -1 || ro.PassageWords != -1 || ro.MaxTokens != 100000 || ro.Candidates != 100 {
		t.Errorf("retrieve options = %+v", ro)
	}
	rec := k.record(Options{}.Chunking)
	for name, want := range map[string]string{"diversity": "1", "dup-threshold": "-1", "passage-words": "-1", "max-tokens": "100000", "candidates": "100"} {
		if rec[name] != want {
			t.Errorf("recorded %s = %q, want %q", name, rec[name], want)
		}
	}
	for name, k := range map[string]Knobs{"-diversity": {Diversity: 1}, "-dup-threshold": {DupThreshold: -1},
		"-passage-words": {PassageWords: -1}, "-sentence-relevance": {SentenceRelevance: -1}, "-sentence-trim": {SentenceTrim: 8}, "-max-tokens": {MaxTokens: 1}, "-candidates": {Candidates: 1}} {
		if err := k.check([]config{{name: "hybrid"}}); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s without a config that reads it: err = %v", name, err)
		}
	}
}

// The arms of grouped fusion reach the library, and the candidate count is
// reported.
func TestKnobs_Grouping(t *testing.T) {
	k, err := ParseOptions(strings.Fields("-group sum -group-files -candidate-docs"))
	if err != nil {
		t.Fatal(err)
	}
	if k != (Knobs{Group: "sum", GroupFiles: true, CandidateDocs: true}) {
		t.Errorf("knobs = %+v", k)
	}
	if rec := k.record(Options{}.Chunking); rec["group"] != "sum" || rec["group-files"] != "true" || len(rec) != 2 {
		t.Errorf("recorded = %v", rec)
	}
	for k, n := range map[Knobs]int{{}: 0, {Group: "max"}: 1, {Group: "sum"}: 1, {GroupFiles: true}: 1, {Group: "sum", GroupFiles: true}: 2} {
		if got := len(k.searchOptions()); got != n {
			t.Errorf("%+v: %d search options, want %d", k, got, n)
		}
	}
	if _, err := ParseOptions(strings.Fields("-group mean")); err == nil {
		t.Error("-group mean accepted")
	}
	if err := (Knobs{CandidateDocs: true}).check([]config{{name: "retrieve", retrieve: true}}); err == nil {
		t.Error("-candidate-docs without a Search config accepted")
	}

	set, err := dataset.LoadBEIR("../dataset/testdata/tiny", "test")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Run(context.Background(), Options{Set: set, WorkDir: t.TempDir(), Configs: []string{"bm25"}, Knobs: k})
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Results[0].CandidateDocs; got <= 0 {
		t.Errorf("BEIR candidate documents = %v", got)
	}
	code, err := dataset.LoadCode("../dataset/testdata/code", "test")
	if err != nil {
		t.Fatal(err)
	}
	rep, err = RunFiles(context.Background(), FileOptions{Code: code, WorkDir: t.TempDir(), Configs: []string{"bm25"}, Knobs: k})
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Results[0].CandidateDocs; got <= 0 {
		t.Errorf("code candidate documents = %v", got)
	}
}

// -fusion reaches the library, and is refused beside a config whose vector
// weight it would ignore.
func TestKnobs_Fusion(t *testing.T) {
	k := Knobs{Fusion: "minmax:0.3"}
	if n := len(k.searchOptions()); n != 1 {
		t.Errorf("%d search options, want 1", n)
	}
	if err := k.check([]config{{name: "hybrid"}, {name: "retrieve", retrieve: true}}); err != nil {
		t.Errorf("fusion refused: %v", err)
	}
	for _, name := range []string{"dense", "hybrid-w2", "q-w4"} {
		c, err := parseConfig(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := k.check([]config{c}); err == nil || !strings.Contains(err.Error(), "-fusion") {
			t.Errorf("%s with -fusion: err = %v", name, err)
		}
	}
}

// A knob nothing reads must stop the run, or an arm would report the shipped
// numbers under the knob's name.
func TestKnobs_UnwiredFailsLoudly(t *testing.T) {
	all := []config{{name: "retrieve", retrieve: true}, {name: "rerank", rerank: true}}
	for name, k := range map[string]Knobs{
		"-rerank-depth": {RerankDepth: 10},
		"-rerank-blend": {RerankBlend: 1},
		"-path-parts":   {PathParts: 2},
	} {
		if err := k.check(all); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: err = %v, want it refused by name", name, err)
		}
	}
	// Wired knobs still need a config that reads them.
	search := []config{{name: "hybrid"}}
	for name, k := range map[string]Knobs{"-min-relevance": {MinRelevance: 0.2}, "-max-per-source": {MaxPerSource: -1}, "-reranker": {Reranker: "x"}} {
		if err := k.check(search); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s without a config that reads it: err = %v", name, err)
		}
		if err := k.check(all); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	set, err := dataset.LoadBEIR("../dataset/testdata/tiny", "test")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), Options{Set: set, WorkDir: t.TempDir(), Configs: []string{"bm25"}, Knobs: Knobs{PathParts: 2}})
	if err == nil || !strings.Contains(err.Error(), "-path-parts") {
		t.Errorf("Run: err = %v", err)
	}
	code, err := dataset.LoadCode("../dataset/testdata/code", "test")
	if err != nil {
		t.Fatal(err)
	}
	_, err = RunFiles(context.Background(), FileOptions{Code: code, WorkDir: t.TempDir(), Configs: []string{"bm25"}, Knobs: Knobs{PathParts: 2}})
	if err == nil || !strings.Contains(err.Error(), "-path-parts") {
		t.Errorf("RunFiles: err = %v", err)
	}
}

func TestQueriesFile_RestrictsAndRecords(t *testing.T) {
	set, err := dataset.LoadBEIR("../dataset/testdata/tiny", "test")
	if err != nil {
		t.Fatal(err)
	}
	path := writeTemp(t, "# identifier queries\r\n\r\nq2\r\n")
	ids, err := ReadQueryIDs(path)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Run(context.Background(), Options{Set: set, WorkDir: t.TempDir(), Configs: []string{"bm25"}, Queries: ids})
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Results[0].QueryIDs; !slices.Equal(got, []string{"q2"}) || !slices.Equal(rep.Queries, []string{"q2"}) {
		t.Errorf("scored %v, recorded %v, want q2", got, rep.Queries)
	}
	if _, err := Run(context.Background(), Options{Set: set, WorkDir: t.TempDir(), Configs: []string{"bm25"}, Queries: []string{"q2", "q3"}}); err == nil || !strings.Contains(err.Error(), "q3") {
		t.Errorf("an unjudged id must be refused, got %v", err)
	}
	if _, err := ReadQueryIDs(writeTemp(t, "# nothing\n")); err == nil {
		t.Error("an empty query file must be refused, not mean every query")
	}

	code, err := dataset.LoadCode("../dataset/testdata/code", "test")
	if err != nil {
		t.Fatal(err)
	}
	frep, err := RunFiles(context.Background(), FileOptions{Code: code, WorkDir: t.TempDir(), Configs: []string{"bm25"}, Queries: []string{"q2"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(frep.Results[0].QueryIDs, []string{"q2"}) || !slices.Equal(frep.Queries, []string{"q2"}) || frep.Docs != 2 {
		t.Errorf("code: %v recorded %v over %d files", frep.Results[0].QueryIDs, frep.Queries, frep.Docs)
	}
}
