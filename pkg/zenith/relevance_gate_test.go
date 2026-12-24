package zenith_test

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// TestRelevanceGate indexes the folder in testdata/relevance with the bundled
// model and scores Search and Retrieve on the questions in queries.txt. It is
// a regression gate, not a benchmark: the set is small and frozen, and the
// floors sit just under what was measured. The corpus is a copy of this
// repository's own code and documents, so it is not updated with them.
//
//	ZENITH_RELEVANCE_GATE=1 CGO_ENABLED=1 go test ./pkg/zenith -run TestRelevanceGate -v
func TestRelevanceGate(t *testing.T) {
	if os.Getenv("ZENITH_RELEVANCE_GATE") == "" {
		t.Skip("set ZENITH_RELEVANCE_GATE=1; needs CGO and the model assets")
	}
	ctx := context.Background()
	db, err := zenith.Open(filepath.Join(t.TempDir(), "gate.db"), zenith.WithRequireSemantic())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, dir := range []string{"code", "prose"} {
		// The last four path components are embedded with each passage, so
		// the layout under testdata is part of the corpus.
		rep, err := db.AddDir(ctx, filepath.Join("testdata", "relevance", dir))
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Failed) > 0 {
			t.Fatalf("indexing %s failed: %v", dir, rep.Failed)
		}
	}

	queries := gateQueries(t, filepath.Join("testdata", "relevance", "queries.txt"))

	// Floors: measured on 2026-12-24 (see the comment on each), less about
	// two questions' worth, for small differences between platforms.
	floors := map[string]gateScore{
		"search code":    {first: 0.54, top5: 0.83, mrr: 0.69}, // measured 0.625 0.917 0.762
		"search prose":   {first: 0.62, top5: 0.79, mrr: 0.71}, // measured 0.708 0.875 0.784
		"retrieve code":  {first: 0.66, top5: 0.87, mrr: 0.78}, // measured 0.750 0.958 0.853
		"retrieve prose": {first: 0.75, top5: 0.79, mrr: 0.78}, // measured 0.833 0.875 0.859

		// Reworded questions that share almost no words with the answer: these
		// fail when the meaning side is lost.
		"search meaning":   {first: 0.55, top5: 0.70, mrr: 0.62}, // measured 0.650 0.800 0.719
		"retrieve meaning": {first: 0.40, top5: 0.70, mrr: 0.53}, // measured 0.500 0.800 0.613

		// Bare identifiers: these fail when the keyword side is lost.
		"search exact":   {first: 0.68, top5: 0.87, mrr: 0.80}, // measured 0.812 1.000 0.906
		"retrieve exact": {first: 0.87, top5: 0.87, mrr: 0.90}, // measured 1.000 1.000 1.000
	}

	paths := []struct {
		name string
		run  func(query string) ([]string, error)
	}{
		{"search", func(q string) ([]string, error) {
			res, err := db.Search(ctx, q, zenith.Limit(50))
			ids := make([]string, len(res))
			for i, r := range res {
				ids[i] = r.ID
			}
			return ids, err
		}},
		{"retrieve", func(q string) ([]string, error) {
			pc, err := db.Retrieve(ctx, q, zenith.RetrieveOptions{})
			ids := make([]string, len(pc.Citations))
			for i, c := range pc.Citations {
				ids[i] = c.ID
			}
			return ids, err
		}},
	}
	for _, p := range paths {
		for _, kind := range []string{"code", "prose", "meaning", "exact"} {
			var got gateScore
			n := 0
			for _, q := range queries {
				if q.kind != kind {
					continue
				}
				n++
				ids, err := p.run(q.text)
				if err != nil {
					t.Fatalf("%s %q: %v", p.name, q.text, err)
				}
				rank := slices.Index(files(ids), q.file) + 1
				if rank == 1 {
					got.first++
				}
				if rank >= 1 && rank <= 5 {
					got.top5++
				}
				if rank >= 1 && rank <= 10 {
					got.mrr += 1 / float64(rank)
				}
				if rank != 1 {
					t.Logf("%s %s: rank %d for %q (want %s)", p.name, kind, rank, q.text, q.file)
				}
			}
			got.first /= float64(n)
			got.top5 /= float64(n)
			got.mrr /= float64(n)

			key := p.name + " " + kind
			floor := floors[key]
			t.Logf("%-15s n=%d first=%.3f top5=%.3f mrr=%.3f", key, n, got.first, got.top5, got.mrr)
			if got.first < floor.first || got.top5 < floor.top5 || got.mrr < floor.mrr {
				t.Errorf("%s fell below its floor: first=%.3f top5=%.3f mrr=%.3f, floor first=%.3f top5=%.3f mrr=%.3f",
					key, got.first, got.top5, got.mrr, floor.first, floor.top5, floor.mrr)
			}
		}
	}
}

// gateScore is the share of questions answered first and in the top five, and
// the mean reciprocal rank in the top ten.
type gateScore struct{ first, top5, mrr float64 }

type gateQuery struct{ kind, text, file string }

func gateQueries(t *testing.T, path string) []gateQuery {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []gateQuery
	for s := bufio.NewScanner(f); s.Scan(); {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p := strings.Split(line, "|")
		if len(p) != 3 {
			t.Fatalf("bad line %q", line)
		}
		out = append(out, gateQuery{p[0], p[1], p[2]})
	}
	if len(out) == 0 {
		t.Fatal("no queries")
	}
	return out
}

// files maps ranked passage ids to the names of their files, each once.
func files(ids []string) []string {
	var out []string
	for _, id := range ids {
		if i := strings.LastIndex(id, "#"); i >= 0 {
			id = id[:i]
		}
		if name := filepath.Base(id); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
