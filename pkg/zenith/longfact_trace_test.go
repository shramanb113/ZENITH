package zenith

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// TestLongFactTrace follows each planted fact of a long-fact set
// (bench/testdata/longfact layout) through every stage of Retrieve and prints
// where it is lost. It is a diagnostic, not a check: it runs only when
// ZENITH_LONGFACT_DIR names the set, and needs the embedding model.
//
//	ZENITH_LONGFACT_DIR=../../bench/testdata/longfact go test -run TestLongFactTrace -v ./pkg/zenith
func TestLongFactTrace(t *testing.T) {
	dir := os.Getenv("ZENITH_LONGFACT_DIR")
	if dir == "" {
		t.Skip("set ZENITH_LONGFACT_DIR to a long-fact set")
	}
	type lcase struct {
		ID       string `json:"_id"`
		Doc      string `json:"doc"`
		Position string `json:"position"`
		Fact     string `json:"fact"`
		Query    string `json:"query"`
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
	}
	var cases []lcase
	docs := map[string]string{}
	for _, line := range strings.Split(read("questions.jsonl"), "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		var c lcase
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatal(err)
		}
		if _, ok := docs[c.Doc]; !ok {
			docs[c.Doc] = read(c.Doc + ".txt")
		}
		cases = append(cases, c)
	}
	notes := map[string]string{}
	for i, n := range strings.Split(read("notes.txt"), "\n") {
		if n = strings.TrimSpace(n); n != "" {
			notes[fmt.Sprintf("note-%03d", i)] = n
		}
	}
	planted := func(c lcase) string {
		p := strings.Split(docs[c.Doc], "\n\n")
		i := len(p) - 1
		switch c.Position {
		case "start":
			i = 1
		case "middle":
			i = len(p) / 2
		}
		p[i] += " " + c.Fact
		return strings.Join(p, "\n\n")
	}
	one := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	only := os.Getenv("ZENITH_LONGFACT_CASE")

	ctx := context.Background()
	for _, c := range cases {
		if only != "" && c.ID != only {
			continue
		}
		db, err := Open(":memory:", WithQueryCacheSize(0), WithCacheSize(0), WithoutWordVectors(), WithRequireSemantic())
		if err != nil {
			t.Fatal(err)
		}
		if err := db.AddBatch(ctx, notes); err != nil {
			t.Fatal(err)
		}
		names := make([]string, 0, len(docs))
		for n := range docs {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			text := docs[n]
			if n == c.Doc {
				text = planted(c)
			}
			if err := db.Add(ctx, n, text); err != nil {
				t.Fatal(err)
			}
		}
		fact := one(c.Fact)

		// 1. Passage split.
		all := db.engine.IDsWithPrefix("")
		var factID string
		var parts []string
		for _, id := range all {
			if p, _ := parseChunkID(id); p == c.Doc {
				parts = append(parts, id)
				if txt, _ := db.engine.GetText(id); strings.Contains(one(txt), fact) {
					factID = id
				}
			}
		}
		slices.Sort(parts)
		factText, _ := db.engine.GetText(factID)
		fmt.Printf("=== %s  q=%q\n", c.ID, c.Query)
		fmt.Printf("  split: %d passages of %s, fact in %q (%d words); %d passages stored\n",
			len(parts), c.Doc, factID, retrieval.WordCount(factText), len(all))
		if factID == "" {
			fmt.Printf("  LOST at split: no passage holds the whole fact\n")
			db.Close()
			continue
		}

		// 2. Every passage's raw evidence and relevance.
		terms, hits, err := db.engine.ExplainIDs(ctx, c.Query, all, nil)
		if err != nil {
			t.Fatal(err)
		}
		rel, err := db.passageRelevance(ctx, c.Query, nil, all)
		if err != nil {
			t.Fatal(err)
		}
		noise, err := db.noiseFloor(ctx)
		if err != nil {
			t.Fatal(err)
		}
		sem := map[string]float64{}
		lex := map[string]float64{}
		for _, h := range hits {
			sem[h.ID], lex[h.ID] = h.Semantic, h.Lexical
		}
		rankBy := func(m map[string]float64) int {
			r := 1
			for _, id := range all {
				if m[id] > m[factID] {
					r++
				}
			}
			return r
		}
		// The fact sentence alone against the query: what the passage would
		// score if the fact were its own passage (the bundled model has no
		// query prefix, so Embed and EmbedQuery agree).
		qv := db.engine.EmbedText(ctx, c.Query) // gte-small is symmetric
		fv := db.engine.EmbedText(ctx, c.Fact)
		alone := cosine(qv, fv)
		fmt.Printf("  terms %v; noise mean %.3f std %.3f\n", terms, noise.Mean, noise.Std)
		fmt.Printf("  fact passage: cosine %.3f (z %.2f, vector rank %d/%d), bm25 %.2f (lexical rank %d), relevance %.3f (rank %d)\n",
			sem[factID], (sem[factID]-noise.Mean)/noise.Std, rankBy(sem), len(all), lex[factID], rankBy(lex), rel[factID], rankBy(rel))
		fmt.Printf("  fact sentence alone: cosine %.3f (z %.2f) -> would be vector rank %d\n",
			alone, (alone-noise.Mean)/noise.Std, func() int {
				r := 1
				for _, id := range all {
					if sem[id] > alone {
						r++
					}
				}
				return r
			}())
		// Every passage judged by its best sentence instead of its one
		// mean-pooled vector: the ceiling of any sentence-level scoring.
		if os.Getenv("ZENITH_LONGFACT_SENTENCES") != "" {
			var texts []string
			owner := []string{}
			for _, id := range all {
				txt, _ := db.engine.GetText(id)
				for _, s := range traceSentences(txt) {
					texts = append(texts, s)
					owner = append(owner, id)
				}
			}
			vecs := db.engine.EmbedTexts(ctx, texts)
			bestSent := map[string]float64{}
			for i, v := range vecs {
				if c := cosine(qv, v); c > bestSent[owner[i]] {
					bestSent[owner[i]] = c
				}
			}
			type kv struct {
				id string
				v  float64
			}
			var order []kv
			for id, v := range bestSent {
				order = append(order, kv{id, v})
			}
			sort.Slice(order, func(i, j int) bool { return order[i].v > order[j].v })
			fmt.Printf("  best sentence: fact passage %.3f, rank %d of %d (%d sentences); top 3:", bestSent[factID], rankBy(bestSent), len(all), len(texts))
			for i := 0; i < 3 && i < len(order); i++ {
				fmt.Printf(" %s %.3f", order[i].id, order[i].v)
			}
			fmt.Println()
		}

		// 3. Fused rank.
		raw, err := db.engine.SearchFilteredWeighted(ctx, c.Query, nil, weightsFor(c.Query, index.Weights{}))
		if err != nil {
			t.Fatal(err)
		}
		fused := -1
		for i, r := range raw {
			if r.ID == factID {
				fused = i + 1
			}
		}
		fmt.Printf("  fused rank %d of %d; top 5:", fused, len(raw))
		for i := 0; i < 5 && i < len(raw); i++ {
			fmt.Printf(" %s(rel %.3f cos %.3f)", raw[i].ID, rel[raw[i].ID], sem[raw[i].ID])
		}
		fmt.Println()
		if len(raw) > 30 {
			raw = raw[:30]
		}
		lost := ""
		if fused < 0 || fused > 30 {
			lost = "candidates (rank > 30)"
		}

		// 4. Relative floor.
		best, bestID := 0.0, ""
		for _, r := range raw {
			if rel[r.ID] > best {
				best, bestID = rel[r.ID], r.ID
			}
		}
		floor := defaultRelativeFloor * best
		fmt.Printf("  floor: best relevance %.3f (%s), floor %.3f, empty below %.2f -> fact %s\n",
			best, bestID, floor, defaultEmptyBelow, map[bool]string{true: "kept", false: "dropped"}[rel[factID] >= floor && best >= defaultEmptyBelow])
		if lost == "" && best < defaultEmptyBelow {
			lost = "empty-below (best relevance < 0.05)"
		} else if lost == "" && rel[factID] < floor {
			lost = fmt.Sprintf("relative floor (%.3f < %.3f)", rel[factID], floor)
		}

		// Each later stage on its own, whatever the earlier ones did: does the
		// fact's passage rank first of its document among the candidates the
		// floor keeps, and does the 150-word window keep the fact?
		firstOfDoc := ""
		for _, r := range raw {
			if p, _ := parseChunkID(r.ID); p == c.Doc && rel[r.ID] >= floor {
				firstOfDoc = r.ID
				break
			}
		}
		trimmed := retrieval.BestPassage(factText, c.Query, 150)
		fmt.Printf("  on its own: first passage of %s past the floor %q; 150-word window keeps fact %v; sem part of relevance %.4f\n",
			c.Doc, firstOfDoc, strings.Contains(one(trimmed), fact),
			1/(1+math.Exp(-(((sem[factID]-noise.Mean)/noise.Std)-2.6)/0.45)))

		// 5. Per-source cap, trim, dedup, MMR, budget: exactly as Retrieve.
		var kept []retrieval.Hit
		for _, r := range raw {
			if rel[r.ID] < floor || best < defaultEmptyBelow {
				continue
			}
			txt, _ := db.engine.GetText(r.ID)
			p, _ := parseChunkID(r.ID)
			kept = append(kept, retrieval.Hit{ID: r.ID, Source: p, Text: retrieval.BestPassage(txt, c.Query, 150)})
		}
		has := func(hs []retrieval.Hit) (bool, bool) {
			for _, h := range hs {
				if h.ID == factID {
					return true, strings.Contains(one(h.Text), fact)
				}
			}
			return false, false
		}
		capped := retrieval.CapPerSource(kept, 1)
		if in, _ := has(kept); in && lost == "" {
			if in2, _ := has(capped); !in2 {
				for _, h := range kept {
					if h.Source == c.Doc {
						lost = fmt.Sprintf("per-source cap (%s of the same document ranks first)", h.ID)
						break
					}
				}
			}
		}
		inKept, inWin := has(kept)
		if lost == "" && inKept && !inWin {
			lost = "BestPassage 150-word trim"
		}
		dd := retrieval.DropNearDuplicates(capped, 0.8, nil)
		if in, _ := has(capped); in && lost == "" {
			if in2, _ := has(dd); !in2 {
				lost = "near-duplicate drop"
			}
		}
		dv := retrieval.Diversify(dd, len(dd), 0.5, nil)
		pc := retrieval.Assemble(dv, retrieval.Budget{MaxTokens: 2000})
		pos := -1
		for i, h := range dv {
			if h.ID == factID {
				pos = i + 1
			}
		}
		fmt.Printf("  after cap %d, dedup %d, MMR position %d, assembled %d passages %d tokens\n", len(capped), len(dd), pos, len(pc.Citations), pc.Tokens)
		found := strings.Contains(one(pc.Text), fact)
		if lost == "" && !found {
			lost = "token budget"
		}
		// Cross-check against the real Retrieve.
		real, err := db.Retrieve(ctx, c.Query, RetrieveOptions{MaxTokens: 2000})
		if err != nil {
			t.Fatal(err)
		}
		realFound := strings.Contains(one(real.Text), fact)
		if found != realFound {
			fmt.Printf("  WARNING: trace says found=%v, Retrieve says %v\n", found, realFound)
		}
		if lost == "" {
			fmt.Printf("  FOUND (%d tokens)\n", real.Tokens)
		} else {
			fmt.Printf("  LOST at %s\n", lost)
		}
		db.Close()
	}
}


// traceSentences splits prose at sentence ends (., ! or ? before a space or
// a line break), dropping empty pieces.
func traceSentences(s string) []string {
	var out []string
	start := 0
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		end := i == len(r)-1
		if !end && (r[i] == '.' || r[i] == '!' || r[i] == '?') && (r[i+1] == ' ' || r[i+1] == '\n') {
			end = true
		}
		if !end && r[i] == '\n' && i+1 < len(r) && r[i+1] == '\n' {
			end = true
		}
		if end {
			if p := strings.TrimSpace(string(r[start : i+1])); p != "" {
				out = append(out, p)
			}
			start = i + 1
		}
	}
	return out
}
