// Package dataset loads retrieval test collections.
package dataset

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/shramanb113/ZENITH/bench/internal/metrics"
)

// Set is one split of a collection.
type Set struct {
	Name, Split string
	Docs        map[string]string      // id -> "title. text", as internal/core/index's TestBEIR builds it
	Queries     map[string]string      // id -> query text
	Qrels       map[string]metrics.Rel // only queries that have a judgement
}

// QueryIDs returns the judged queries, sorted, so runs are repeatable.
func (s *Set) QueryIDs() []string {
	ids := make([]string, 0, len(s.Qrels))
	for id := range s.Qrels {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// LoadBEIR reads a directory in the layout of the official BEIR zips.
// split is the qrels file name: test, dev or train.
func LoadBEIR(dir, split string) (*Set, error) {
	s := &Set{
		Name: filepath.Base(dir), Split: split,
		Docs: map[string]string{}, Queries: map[string]string{}, Qrels: map[string]metrics.Rel{},
	}
	type record struct {
		ID    string `json:"_id"`
		Title string `json:"title"`
		Text  string `json:"text"`
	}
	jsonl := func(name string, add func(record)) error {
		return lines(filepath.Join(dir, name), func(line string) error {
			var r record
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				return err
			}
			add(r)
			return nil
		})
	}
	if err := jsonl("corpus.jsonl", func(r record) { s.Docs[r.ID] = strings.TrimSpace(r.Title + ". " + r.Text) }); err != nil {
		return nil, err
	}
	if err := jsonl("queries.jsonl", func(r record) { s.Queries[r.ID] = r.Text }); err != nil {
		return nil, err
	}
	err := lines(filepath.Join(dir, "qrels", split+".tsv"), func(line string) error {
		p := strings.Split(line, "\t")
		if len(p) < 3 || p[0] == "query-id" {
			return nil
		}
		grade, err := strconv.Atoi(strings.TrimSpace(p[2]))
		if err != nil {
			return err
		}
		if _, known := s.Queries[p[0]]; !known || grade <= 0 {
			return nil
		}
		if s.Qrels[p[0]] == nil {
			s.Qrels[p[0]] = metrics.Rel{}
		}
		s.Qrels[p[0]][p[1]] = grade
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(s.Docs) == 0 || len(s.Qrels) == 0 {
		return nil, fmt.Errorf("%s (%s): %d documents, %d judged queries", dir, split, len(s.Docs), len(s.Qrels))
	}
	return s, nil
}

// lines calls fn for every non-empty line of path.
func lines(path string, fn func(string) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for n := 1; sc.Scan(); n++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		if err := fn(sc.Text()); err != nil {
			return fmt.Errorf("%s:%d: %w", path, n, err)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
