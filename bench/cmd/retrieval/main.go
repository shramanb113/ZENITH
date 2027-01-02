// Command retrieval scores ZENITH on a BEIR-layout collection. See design/EVAL.md.
//
//	go run ./cmd/retrieval -data .cache/beir/scifact -config hybrid,retrieve -out scifact.json
//	go run ./cmd/retrieval -config longfact
//	go run ./cmd/retrieval -compare before.json after.json
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/bench/internal/evalrun"
	"github.com/shramanb113/ZENITH/bench/internal/sysinfo"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "retrieval:", err)
		os.Exit(1)
	}
}

func run() error {
	data := flag.String("data", "", "collection directory (corpus.jsonl, queries.jsonl, qrels/)")
	split := flag.String("split", "test", "qrels file: test, dev or train")
	code := flag.String("code", "", "code collection directory (snapshots/, queries.jsonl, qrels/), instead of -data")
	work := flag.String("work", os.TempDir(), "where to build indexes")
	configs := flag.String("config", "bm25,dense,hybrid,hybrid-w2,retrieve", "comma-separated: bm25, dense, hybrid, hybrid-wN, q-wN, rerank, retrieve; or longfact alone")
	models := flag.String("models", "", "models directory, for the reranker")
	model := flag.String("model", "", "embedding model id (default: the bundled one), or ollama:<name> for a model served by Ollama")
	maxQ := flag.Int("max-queries", 0, "score only the first N queries (0 = all)")
	out := flag.String("out", "", "write the report, with per-query scores, to this JSON file")
	var chunking zenith.ChunkOptions
	flag.IntVar(&chunking.MaxTokens, "chunk-tokens", 0, "tokens per passage (0 = as shipped)")
	flag.IntVar(&chunking.Window, "window", 0, "tokens the model reads (0 = its default)")
	flag.BoolVar(&chunking.Disabled, "whole", false, "do not measure passages against the model; with -chunk-tokens 1000000 files stay whole")
	var knobs evalrun.Knobs
	evalrun.BindKnobs(flag.CommandLine, &knobs)
	reuse := flag.Bool("reuse", false, "keep an index whose <db>.stamp matches this program, code, model, chunking and input")
	queriesFile := flag.String("queries", "", "score only the query ids listed in this file, one per line")
	longFact := flag.String("longfact", "testdata/longfact", "planted-fact set, for -config longfact")
	compare := flag.Bool("compare", false, "compare two reports: -compare before.json after.json")
	flag.Parse()

	if *compare {
		if flag.NArg() != 2 {
			return fmt.Errorf("-compare needs two report files")
		}
		a, err := read(flag.Arg(0))
		if err != nil {
			return err
		}
		b, err := read(flag.Arg(1))
		if err != nil {
			return err
		}
		s, err := evalrun.Compare(a, b)
		fmt.Print(s)
		return err
	}
	planted := *configs == "longfact"
	if planted && (*data != "" || *code != "" || *queriesFile != "" || *maxQ != 0 || *reuse) {
		return fmt.Errorf("-config longfact takes none of -data, -code, -queries, -max-queries and -reuse")
	}
	if !planted && (*data == "") == (*code == "") {
		return fmt.Errorf("exactly one of -data and -code is required")
	}
	var queries []string
	if *queriesFile != "" {
		var err error
		if queries, err = evalrun.ReadQueryIDs(*queriesFile); err != nil {
			return err
		}
	}
	revision := commit() // before the run: files may be edited while it works
	built := indexCommit()
	logf := func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }
	var score func() (*evalrun.Report, error)
	if planted {
		set, err := dataset.LoadLongFact(*longFact)
		if err != nil {
			return err
		}
		score = func() (*evalrun.Report, error) {
			return evalrun.RunLongFact(context.Background(), evalrun.LongFactOptions{
				Set: set, Chunking: chunking, ModelsDir: *models, Model: *model, Knobs: knobs, Log: logf,
			})
		}
	} else if *code != "" {
		set, err := dataset.LoadCode(*code, *split)
		if err != nil {
			return err
		}
		score = func() (*evalrun.Report, error) {
			return evalrun.RunFiles(context.Background(), evalrun.FileOptions{
				Code: set, Chunking: chunking, WorkDir: *work, ModelsDir: *models, Model: *model,
				Configs: strings.Split(*configs, ","), MaxQueries: *maxQ, Log: logf,
				Knobs: knobs, Queries: queries, Reuse: *reuse, Commit: built,
			})
		}
	} else {
		set, err := dataset.LoadBEIR(*data, *split)
		if err != nil {
			return err
		}
		score = func() (*evalrun.Report, error) {
			return evalrun.Run(context.Background(), evalrun.Options{
				Set: set, Chunking: chunking, WorkDir: *work, ModelsDir: *models, Model: *model,
				Configs: strings.Split(*configs, ","), MaxQueries: *maxQ, Log: logf,
				Knobs: knobs, Queries: queries, Reuse: *reuse, Commit: built,
			})
		}
	}
	if err := os.MkdirAll(*work, 0o755); err != nil {
		return err
	}
	rep, err := score()
	if err != nil {
		return err
	}
	rep.Commit, rep.Machine = revision, sysinfo.Collect().String()+", "+os.Getenv("PROCESSOR_IDENTIFIER")

	fmt.Printf("%s/%s  %d docs  %d queries  model %s  commit %s\n%s\n\n", rep.Dataset, rep.Split, rep.Docs,
		len(rep.Results[0].QueryIDs), rep.Model, rep.Commit, rep.Machine)
	if len(rep.Config) > 0 {
		fmt.Printf("settings: %v\n\n", rep.Config)
	}
	if planted {
		r := rep.Results[0]
		fmt.Printf("longfact: found %.0f of %d, %.0f tokens, p50 %.1f ms\n",
			r.Mean[evalrun.Found]*float64(len(r.QueryIDs)), len(r.QueryIDs), r.Tokens, r.P50)
		return write(*out, rep)
	}
	fmt.Println("| config | nDCG@10 | Recall@10 | P@3 | MRR@10 | Hit@10 | Hit@6 | p50 ms | p95 ms | p99 ms | index s | MB | tokens |")
	fmt.Println("|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, r := range rep.Results {
		tokens := ""
		if r.Tokens > 0 {
			tokens = fmt.Sprintf("%.0f", r.Tokens)
		}
		fmt.Printf("| %s (%s) | %.4f | %.4f | %.4f | %.4f | %.4f | %.4f | %.1f | %.1f | %.1f | %.0f | %.1f | %s |\n", r.Name, r.Label,
			r.Mean[evalrun.NDCG10], r.Mean[evalrun.Recall10], r.Mean[evalrun.Precision3], r.Mean[evalrun.MRR10], r.Mean[evalrun.Hit10], r.Mean[evalrun.Hit6],
			r.P50, r.P95, r.P99, r.IndexSeconds, float64(r.Bytes)/1e6, tokens)
	}
	for _, r := range rep.Results {
		if n, ok := r.Mean[evalrun.Sources]; ok {
			fmt.Printf("\n%s: %.2f sources per query; Search cut to the same number per query: nDCG@10 %.4f, Recall@10 %.4f\n",
				r.Name, n, r.Mean[evalrun.MatchedNDCG10], r.Mean[evalrun.MatchedRecall])
		}
		if r.CandidateDocs > 0 {
			fmt.Printf("%s: %.1f distinct documents in the candidate list\n", r.Name, r.CandidateDocs)
		}
	}
	return write(*out, rep)
}

// write saves the report to path, if one was given.
func write(path string, rep *evalrun.Report) error {
	if path == "" {
		return nil
	}
	b, err := json.MarshalIndent(rep, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func read(path string) (*evalrun.Report, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r evalrun.Report
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, nil
}

// commit is the checked-out commit, marked when tracked files differ from it.
func commit() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(out))
	if exec.Command("git", "diff", "--quiet", "HEAD").Run() != nil {
		id += "+changes"
	}
	return id
}

// indexPaths is the code that decides what an index holds: the library and the
// harness that feeds it.
var indexPaths = []string{":/pkg", ":/internal", ":/go.mod", ":/go.sum", ":/bench/internal", ":/bench/go.mod", ":/bench/go.sum"}

// indexCommit is the last commit that changed indexPaths, or "" when that does
// not describe the files on disk, so that -reuse rebuilds.
func indexCommit() string {
	git := func(args ...string) (string, bool) {
		out, err := exec.Command("git", append(append(args, "--"), indexPaths...)...).Output()
		return strings.TrimSpace(string(out)), err == nil
	}
	changed, ok := git("status", "--porcelain", "--untracked-files=all")
	if !ok || changed != "" {
		return ""
	}
	id, ok := git("log", "-1", "--format=%h")
	if !ok {
		return ""
	}
	return id
}
