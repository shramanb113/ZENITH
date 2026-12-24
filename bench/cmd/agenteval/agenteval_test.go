package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// fakeModel replays scripted responses. No test here touches the network.
type fakeModel struct {
	script   []string
	requests []anthropic.MessageNewParams
}

func (f *fakeModel) send(_ context.Context, p anthropic.MessageNewParams) (*anthropic.Message, error) {
	f.requests = append(f.requests, p)
	if len(f.script) == 0 {
		return nil, errors.New("script ended")
	}
	var m anthropic.Message
	err := json.Unmarshal([]byte(f.script[0]), &m)
	f.script = f.script[1:]
	return &m, err
}

func toolUse(name, input string) string {
	return `{"type":"message","role":"assistant","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t1","name":"` +
		name + `","input":` + input + `}],"usage":{"input_tokens":1000,"output_tokens":100}}`
}

const final = `{"type":"message","role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"42"}],` +
	`"usage":{"input_tokens":10,"cache_read_input_tokens":1000,"output_tokens":20}}`

var testPrices = prices{In: 4, Out: 20, CacheRead: 0.2, CacheWrite: 5}

func testEnv(t *testing.T) *env {
	t.Helper()
	work := t.TempDir()
	root := filepath.Join(work, "corpus")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "answer.md"), []byte("# Notes\n\nThe marmalade setting is 42.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Only the keyword index: the zenith arm needs a model.
	e, closeEnv, err := newEnv(context.Background(), work, root, []string{"answer.md"}, []string{armGrep, armKeyword}, "bundled", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeEnv)
	return e
}

func testRunner(t *testing.T, m messenger, limit float64) *runner {
	t.Helper()
	b, err := openBudget(filepath.Join(t.TempDir(), "spend.jsonl"), limit, testPrices)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.close)
	return &runner{model: m, name: "fake", effort: "medium", maxTurns: 5, budget: b, env: testEnv(t)}
}

func lastResult(t *testing.T, f *fakeModel) string {
	t.Helper()
	body, err := json.Marshal(f.requests[len(f.requests)-1].Messages)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestLoopRunsEveryArmsTools(t *testing.T) {
	for _, c := range []struct{ arm, tool, input string }{
		{armGrep, "grep", `{"pattern":"marmalade"}`},
		{armGrep, "read_file", `{"path":"answer.md"}`},
		{armKeyword, "retrieve", `{"query":"marmalade setting"}`},
	} {
		f := &fakeModel{script: []string{toolUse(c.tool, c.input), final}}
		r := testRunner(t, f, 10)
		res, err := r.ask(context.Background(), question{ID: "q", Question: "?"}, c.arm)
		if err != nil {
			t.Fatal(err)
		}
		if res.Answer != "42" || res.Stop != "end_turn" || res.Turns != 2 || len(res.Calls) != 1 {
			t.Fatalf("%s/%s: %+v", c.arm, c.tool, res)
		}
		if got := lastResult(t, f); c.tool == "retrieve" && !strings.Contains(got, `[1] answer.md:`) {
			t.Fatalf("source not named relative to the repository: %s", got)
		}
		if got := lastResult(t, f); !strings.Contains(got, "marmalade setting is 42") || strings.Contains(got, `"is_error":true`) {
			t.Fatalf("%s/%s: tool result not returned: %s", c.arm, c.tool, got)
		}
		want := testPrices.cost(usage{Input: 1010, CacheRead: 1000, Output: 120})
		if diff := res.USD - want; diff > 1e-12 || diff < -1e-12 || r.budget.spent != res.USD {
			t.Fatalf("cost %v (spent %v), want %v", res.USD, r.budget.spent, want)
		}
	}
}

func TestReadFileStaysInTheCorpus(t *testing.T) {
	e := testEnv(t)
	for _, p := range []string{"../keyword.db", "/etc/passwd", "nope.go"} {
		if _, err := e.read(p, 0, 0); err == nil {
			t.Errorf("read %q was allowed", p)
		}
	}
}

func TestSpendingLimitStopsBeforeTheRequest(t *testing.T) {
	f := &fakeModel{script: []string{final}}
	r := testRunner(t, f, 0.01) // less than one worst-case response
	_, err := r.ask(context.Background(), question{ID: "q", Question: "?"}, armGrep)
	if !errors.Is(err, errBudget) || len(f.requests) != 0 {
		t.Fatalf("err %v, %d requests sent", err, len(f.requests))
	}
}

func TestSpendIsRemembered(t *testing.T) {
	file := filepath.Join(t.TempDir(), "spend.jsonl")
	b, err := openBudget(file, 1, testPrices)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.add(0.9, usage{}, "earlier"); err != nil {
		t.Fatal(err)
	}
	b.close()
	b, err = openBudget(file, 1, testPrices)
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	if err := b.allows(0.2, 0); !errors.Is(err, errBudget) {
		t.Fatalf("an earlier run's spend was forgotten: %v", err)
	}
}

func TestUnansweredRequestIsCountedAtWorstCase(t *testing.T) {
	r := testRunner(t, &fakeModel{}, 10)
	res, err := r.ask(context.Background(), question{ID: "q", Question: "?"}, armGrep)
	if err != nil || res.Stop != "error" || res.USD <= maxOutput*testPrices.Out/1e6 {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestRunSkipsAnsweredAndReportsVerdicts(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "results.jsonl")
	qs := []question{{ID: "q01", Question: "?", Answer: "42"}}
	f := &fakeModel{script: []string{final}}
	r := testRunner(t, f, 10)
	for range 2 {
		if err := runAll(context.Background(), r, qs, []string{armGrep}, "bundled", file, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.requests) != 1 {
		t.Fatalf("%d requests, want 1", len(f.requests))
	}
	set := questionSet{Questions: qs}
	var out strings.Builder
	if err := writeReport(dir, set, &out); err != nil {
		t.Fatal(err)
	}
	sheet, err := os.ReadFile(filepath.Join(dir, "judge.md"))
	if err != nil || strings.Contains(string(sheet), armGrep) {
		t.Fatalf("the sheet names the arm (or %v):\n%s", err, sheet)
	}
	csvFile := filepath.Join(dir, "verdicts.csv")
	data, err := os.ReadFile(csvFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(csvFile, []byte(strings.Replace(string(data), ",\n", ",y\n", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := writeReport(dir, set, &out); err != nil {
		t.Fatal(err)
	}
	if f := strings.Fields(strings.Split(out.String(), "\n")[1]); f[2] != "1" || f[3] != "1" {
		t.Fatalf("report:\n%s", out.String())
	}
}

// Every answer is pinned to lines of the corpus commit.
func TestQuestionsMatchTheCorpus(t *testing.T) {
	set, err := loadQuestions()
	if err != nil {
		t.Fatal(err)
	}
	if exec.Command("git", "cat-file", "-e", set.Commit+"^{commit}").Run() != nil {
		t.Skip("the corpus commit is not in this clone")
	}
	root := t.TempDir()
	files, err := exportCorpus("../../..", set.Commit, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Questions) != 30 {
		t.Errorf("%d questions", len(set.Questions))
	}
	seen := map[string]bool{}
	for _, q := range set.Questions {
		if seen[q.ID] || q.Question == "" || q.Answer == "" || len(q.Evidence) == 0 {
			t.Errorf("%s: duplicate or incomplete", q.ID)
		}
		seen[q.ID] = true
		for _, e := range q.Evidence {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(e.File)))
			if err != nil {
				t.Errorf("%s: %v", q.ID, err)
				continue
			}
			lines := strings.Split(string(data), "\n")
			if e.Start < 1 || e.End < e.Start || e.End > len(lines) ||
				!strings.Contains(strings.Join(lines[e.Start-1:e.End], "\n"), e.Contains) {
				t.Errorf("%s: %s:%d-%d does not hold %q", q.ID, e.File, e.Start, e.End, e.Contains)
			}
		}
	}
	for _, f := range files {
		if strings.Contains(f, "agenteval") {
			t.Errorf("the corpus holds the questions: %s", f)
		}
	}
}
