// Command unanswerable asks questions a corpus cannot answer, and questions it
// can, and reports how often shipped Retrieve returns nothing at each
// EmptyBelow. See design/EVAL.md.
//
//	go run ./cmd/unanswerable -beir .cache/beir -code <dir of source files> -work <dir> -out report.json
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/bench/internal/evalrun"
	"github.com/shramanb113/ZENITH/bench/internal/sysinfo"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "unanswerable:", err)
		os.Exit(1)
	}
}

func run() error {
	beir := flag.String("beir", ".cache/beir", "directory holding scifact and nfcorpus")
	code := flag.String("code", "", "directory of source files, an unrelated corpus (skipped when empty)")
	longFact := flag.String("longfact", "testdata/longfact", "planted-fact set")
	n := flag.Int("n", 150, "questions per BEIR set, spread evenly over the ids")
	work := flag.String("work", "", "where to build indexes (default: in memory)")
	models := flag.String("models", "", "models directory")
	model := flag.String("model", "", "embedding model id (default: the bundled one)")
	out := flag.String("out", "", "write the report, with every query's scores, to this JSON file")
	sweep := flag.String("sweep", "0,0.05,0.1,0.2,0.3", "EmptyBelow values; 0 means never empty")
	var knobs evalrun.Knobs
	evalrun.BindKnobs(flag.CommandLine, &knobs)
	flag.Parse()

	var thresholds []float64
	for _, s := range strings.Split(*sweep, ",") {
		t, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || !(t >= 0 && t <= 1) {
			return fmt.Errorf("-sweep: %q is not a number from 0 to 1", s)
		}
		thresholds = append(thresholds, t)
	}

	sets := map[string]*dataset.Set{}
	asks := map[string]evalrun.Ask{}
	for name, split := range map[string]string{"scifact": "train", "nfcorpus": "dev"} {
		set, err := dataset.LoadBEIR(filepath.Join(*beir, name), split)
		if err != nil {
			return err
		}
		sets[name] = set
		asks[name] = evalrun.Ask{Name: name, IDs: evalrun.Sample(set.QueryIDs(), *n), Queries: set.Queries, Rel: set.Qrels}
	}
	own := func(name string) evalrun.Ask {
		a := asks[name]
		a.Answerable = true
		return a
	}
	other := func(name string) evalrun.Ask {
		a := asks[name]
		a.Rel = nil
		return a
	}
	facts, err := dataset.LoadLongFact(*longFact)
	if err != nil {
		return err
	}
	planted, plain := evalrun.LongFactCorpora(facts)
	plain.Asks = []evalrun.Ask{other("scifact"), other("nfcorpus")}

	corpora := append(planted, plain,
		evalrun.Corpus{Name: "scifact", Docs: sets["scifact"].Docs, Asks: []evalrun.Ask{own("scifact"), other("nfcorpus")}},
		evalrun.Corpus{Name: "nfcorpus", Docs: sets["nfcorpus"].Docs, Asks: []evalrun.Ask{own("nfcorpus"), other("scifact")}},
	)
	if *code != "" {
		corpora = append(corpora, evalrun.Corpus{Name: "gosource", Dir: *code, Asks: []evalrun.Ask{other("scifact"), other("nfcorpus")}})
	}
	if *work != "" {
		if err := os.MkdirAll(*work, 0o755); err != nil {
			return err
		}
	}
	revision := commit()
	rep, err := evalrun.RunUnanswerable(context.Background(), evalrun.UnanswerableOptions{
		Corpora: corpora, Thresholds: thresholds, WorkDir: *work, ModelsDir: *models, Model: *model, Knobs: knobs,
		Log: func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) },
	})
	if err != nil {
		return err
	}
	rep.Commit, rep.Machine = revision, sysinfo.Collect().String()
	print(rep)
	if *out == "" {
		return nil
	}
	b, err := json.MarshalIndent(rep, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(*out, b, 0o644)
}

func print(rep *evalrun.UnanswerableReport) {
	fmt.Printf("commit %s  %s\n\n", rep.Commit, rep.Machine)
	fmt.Println("| questions -> corpus | answerable | n | EmptyBelow | returns nothing | passages | tokens | holds an answer |")
	fmt.Println("|---|---|---|---|---|---|---|---|")
	for _, p := range rep.Pairs {
		for _, r := range p.Rows {
			right := ""
			if p.Answerable {
				right = fmt.Sprintf("%.1f%%", 100*r.Right)
			}
			fmt.Printf("| %s -> %s | %v | %d | %g | %.1f%% | %.2f | %.0f | %s |\n",
				p.Questions, p.Corpus, p.Answerable, len(p.Probes), r.EmptyBelow, 100*r.Empty, r.Passages, r.Tokens, right)
		}
	}

	quantiles := []float64{0, 0.05, 0.1, 0.25, 0.5, 0.75, 0.9, 0.95, 1}
	fmt.Println("\nTop relevance per query:")
	fmt.Println("\n| questions -> corpus | answerable | min | p5 | p10 | p25 | p50 | p75 | p90 | p95 | max |")
	fmt.Println("|---|---|---|---|---|---|---|---|---|---|---|")
	for _, p := range rep.Pairs {
		tops := make([]float64, len(p.Probes))
		for i, q := range p.Probes {
			tops[i] = q.Top
		}
		slices.Sort(tops)
		fmt.Printf("| %s -> %s | %v |", p.Questions, p.Corpus, p.Answerable)
		for _, q := range quantiles {
			fmt.Printf(" %.3f |", tops[int(q*float64(len(tops)-1)+0.5)])
		}
		fmt.Println()
	}

	// Each unanswerable pair against the answerable questions of the same
	// corpus, or all of them for a corpus that has none.
	var answerable []evalrun.Pair
	for _, p := range rep.Pairs {
		if p.Answerable {
			answerable = append(answerable, p)
		}
	}
	fmt.Println("\nSeparation by one threshold, chosen on these scores:")
	fmt.Println("\n| unanswerable pair | against answerable | AUC | best threshold | answerable kept | unanswerable emptied |")
	fmt.Println("|---|---|---|---|---|---|")
	line := func(name string, against string, a, u []evalrun.Pair) {
		s := evalrun.Separate(a, u)
		fmt.Printf("| %s | %s | %.3f | %.4f | %.1f%% | %.1f%% |\n", name, against, s.AUC, s.Threshold,
			100*s.AnswerableKept, 100*s.UnanswerableEmpty)
	}
	var unanswerable []evalrun.Pair
	for _, p := range rep.Pairs {
		if p.Answerable {
			continue
		}
		unanswerable = append(unanswerable, p)
		a, against := answerable, "all"
		if i := slices.IndexFunc(answerable, func(q evalrun.Pair) bool { return q.Corpus == p.Corpus }); i >= 0 {
			a, against = answerable[i:i+1], p.Corpus
		}
		line(p.Questions+" -> "+p.Corpus, against, a, []evalrun.Pair{p})
	}
	line("all pooled", "all", answerable, unanswerable)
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
