package dataset

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/shramanb113/ZENITH/bench/internal/metrics"
)

// Code is one split of a code-search collection: issues as queries, the files
// that fixed each one as the answers, each against the source as it was before
// the fix.
type Code struct {
	Name, Split string
	Snapshots   map[string]string      // snapshot id -> directory
	SnapshotOf  map[string]string      // query id -> snapshot id
	Queries     map[string]string      // query id -> issue text
	Qrels       map[string]metrics.Rel // query id -> relative '/' paths
}

// QueryIDs returns the judged queries, sorted.
func (c *Code) QueryIDs() []string {
	ids := make([]string, 0, len(c.Qrels))
	for id := range c.Qrels {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// LoadCode reads dir/snapshots/<id>/, dir/queries.jsonl (fields _id, text,
// snapshot) and dir/qrels/<split>.tsv. Only queries with a judgement are kept.
func LoadCode(dir, split string) (*Code, error) {
	c := &Code{
		Name: filepath.Base(dir), Split: split,
		Snapshots: map[string]string{}, SnapshotOf: map[string]string{},
		Queries: map[string]string{}, Qrels: map[string]metrics.Rel{},
	}
	queries, snapshotOf := map[string]string{}, map[string]string{}
	err := lines(filepath.Join(dir, "queries.jsonl"), func(line string) error {
		var r struct {
			ID       string `json:"_id"`
			Text     string `json:"text"`
			Snapshot string `json:"snapshot"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return err
		}
		queries[r.ID], snapshotOf[r.ID] = r.Text, r.Snapshot
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = lines(filepath.Join(dir, "qrels", split+".tsv"), func(line string) error {
		p := strings.Split(line, "\t")
		if len(p) < 3 || p[0] == "query-id" {
			return nil
		}
		grade, err := strconv.Atoi(strings.TrimSpace(p[2]))
		if err != nil {
			return err
		}
		id := p[0]
		if _, known := queries[id]; !known || grade <= 0 {
			return nil
		}
		if c.Qrels[id] == nil {
			c.Qrels[id] = metrics.Rel{}
		}
		c.Qrels[id][p[1]] = grade
		return nil
	})
	if err != nil {
		return nil, err
	}
	for id := range c.Qrels {
		snap := snapshotOf[id]
		path := filepath.Join(dir, "snapshots", snap)
		if st, err := os.Stat(path); snap == "" || err != nil || !st.IsDir() {
			return nil, fmt.Errorf("query %s: no snapshot %q under %s", id, snap, dir)
		}
		c.Queries[id], c.SnapshotOf[id], c.Snapshots[snap] = queries[id], snap, path
	}
	if len(c.Qrels) == 0 {
		return nil, fmt.Errorf("%s: no judged queries in split %q", dir, split)
	}
	return c, nil
}
