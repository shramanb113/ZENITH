// Command agenteval asks a model questions about this repository, once per way
// of looking things up, and records tokens, cost and time. Correctness is judged
// by hand. See README.md in this folder.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

//go:embed questions.json
var questionsJSON []byte

type question struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Question string     `json:"question"`
	Answer   string     `json:"answer"`
	Evidence []evidence `json:"evidence"`
}

type evidence struct {
	File     string `json:"file"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
	Contains string `json:"contains"`
}

type questionSet struct {
	Commit    string     `json:"commit"`
	Questions []question `json:"questions"`
}

func loadQuestions() (questionSet, error) {
	var s questionSet
	err := json.Unmarshal(questionsJSON, &s)
	return s, err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "agenteval:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		repo     = flag.String("repo", "..", "repository the corpus is taken from")
		out      = flag.String("out", "results/agenteval", "folder for results, spend ledger and the judging sheet")
		doRun    = flag.Bool("run", false, "call the model (paid). Without it, only the plan is printed")
		maxUSD   = flag.Float64("max-usd", 0, "hard spending limit in US dollars over all runs that share -out (required with -run)")
		model    = flag.String("model", "claude-opus-5-6", "model, the same for every arm")
		effort   = flag.String("effort", "medium", "effort: low, medium, high, xhigh or max")
		priceIn  = flag.Float64("price-in", 4, "US dollars per million input tokens")
		priceOut = flag.Float64("price-out", 20, "US dollars per million output tokens")
		priceCR  = flag.Float64("price-cache-read", 0.2, "US dollars per million cache-read tokens")
		priceCW  = flag.Float64("price-cache-write", 5, "US dollars per million cache-write tokens")
		maxTurns = flag.Int("max-turns", 20, "model requests allowed per question")
		armList  = flag.String("arms", strings.Join(armNames, ","), "arms to run")
		only     = flag.String("only", "", "comma-separated question ids (default: all)")
		embedder = flag.String("embedder", "bundled", "embedder of the zenith arm: bundled (what zenith-mcp uses with no flags) or ollama[:model]")
		index    = flag.Bool("index", false, "build the indexes under -out and exit, without calling the model")
		report   = flag.Bool("report", false, "write the judging sheet and summarize results, then exit")
	)
	flag.Parse()

	set, err := loadQuestions()
	if err != nil {
		return err
	}
	if *report {
		return writeReport(*out, set, os.Stdout)
	}
	arms := strings.Split(*armList, ",")
	for _, a := range arms {
		if !validArm(a) {
			return fmt.Errorf("unknown arm %q (have %s)", a, strings.Join(armNames, ", "))
		}
	}
	questions, err := pick(set.Questions, *only)
	if err != nil {
		return err
	}
	fmt.Printf("corpus: %s at %s\nmodel: %s, effort %s\n%d questions x %d arms = %d runs\n",
		*repo, set.Commit, *model, *effort, len(questions), len(arms), len(questions)*len(arms))
	if !*doRun && !*index {
		fmt.Println("dry run: nothing was sent. Add -run -max-usd N to call the model.")
		return nil
	}
	ctx := context.Background()
	if *index {
		_, closeEnv, err := prepare(ctx, *repo, set.Commit, *out, arms, *embedder)
		if err == nil {
			closeEnv()
		}
		return err
	}
	if *maxUSD <= 0 {
		return errors.New("-run needs -max-usd, a limit above 0")
	}
	if *model != "claude-opus-5-6" && !flagsSet("price-in", "price-out", "price-cache-read", "price-cache-write") {
		return errors.New("the default prices are for claude-opus-5-6: give all four -price flags for another model")
	}
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		return errors.New("set ANTHROPIC_API_KEY")
	}
	env, closeEnv, err := prepare(ctx, *repo, set.Commit, *out, arms, *embedder)
	if err != nil {
		return err
	}
	defer closeEnv()

	budget, err := openBudget(filepath.Join(*out, "spend.jsonl"), *maxUSD,
		prices{In: *priceIn, Out: *priceOut, CacheRead: *priceCR, CacheWrite: *priceCW})
	if err != nil {
		return err
	}
	defer budget.close()

	client := anthropic.NewClient(option.WithAPIKey(key))
	r := &runner{
		model: sdkModel{client}, name: *model, effort: *effort, maxTurns: *maxTurns,
		budget: budget, env: env,
	}
	return runAll(ctx, r, questions, arms, *embedder, filepath.Join(*out, "results.jsonl"), os.Stdout)
}

// prepare exports the corpus and indexes it under out. Indexes are kept, so a
// later run only checks that the files are unchanged.
func prepare(ctx context.Context, repo, commit, out string, arms []string, embedder string) (*env, func(), error) {
	work, err := filepath.Abs(filepath.Join(out, "work", commit))
	if err != nil {
		return nil, nil, err
	}
	root := filepath.Join(work, "corpus")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, nil, err
	}
	files, err := exportCorpus(repo, commit, root)
	if err != nil {
		return nil, nil, err
	}
	fmt.Printf("corpus files: %d\n", len(files))
	return newEnv(ctx, work, root, files, arms, embedder, os.Stdout)
}

func flagsSet(names ...string) bool {
	seen := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { seen[f.Name] = true })
	for _, n := range names {
		if !seen[n] {
			return false
		}
	}
	return true
}

func pick(all []question, only string) ([]question, error) {
	if only == "" {
		return all, nil
	}
	var out []question
	for _, id := range strings.Split(only, ",") {
		n := len(out)
		for _, q := range all {
			if q.ID == id {
				out = append(out, q)
			}
		}
		if len(out) == n {
			return nil, fmt.Errorf("no question %q", id)
		}
	}
	return out, nil
}
