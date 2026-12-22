package dataset

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/metrics"
)

func TestLoadCode_Fixture(t *testing.T) {
	c, err := LoadCode("testdata/code", "test")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "code" || c.Split != "test" {
		t.Fatalf("name %q split %q", c.Name, c.Split)
	}
	if got := c.QueryIDs(); !reflect.DeepEqual(got, []string{"q1", "q2"}) {
		t.Fatalf("QueryIDs = %v (only judged queries, sorted)", got)
	}
	if c.SnapshotOf["q1"] != "v1" || c.SnapshotOf["q2"] != "v2" {
		t.Fatalf("SnapshotOf = %v", c.SnapshotOf)
	}
	if !reflect.DeepEqual(c.Qrels["q2"], metrics.Rel{"internal/cache.py": 1}) {
		t.Fatalf("qrels = %v", c.Qrels["q2"])
	}
	for _, id := range []string{"v1", "v2"} {
		if _, err := os.Stat(c.Snapshots[id]); err != nil {
			t.Fatalf("snapshot %s: %v", id, err)
		}
	}
	if filepath.Base(c.Snapshots["v1"]) != "v1" {
		t.Fatalf("Snapshots = %v", c.Snapshots)
	}
}
