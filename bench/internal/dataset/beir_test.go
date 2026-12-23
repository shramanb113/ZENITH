package dataset

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/metrics"
)

func TestLoadBEIR(t *testing.T) {
	s, err := LoadBEIR("testdata/tiny", "test")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "tiny" || s.Split != "test" {
		t.Errorf("name/split = %q/%q", s.Name, s.Split)
	}
	if got := s.Docs["d1"]; got != "Token expiry. An expired token returns status 401 from the gateway." {
		t.Errorf("d1 = %q", got)
	}
	// an empty title leaves ". text", trimmed only of spaces, as beir_test.go does
	if got := s.Docs["d2"]; got != ". Connections are pooled and reused between requests." {
		t.Errorf("d2 = %q", got)
	}
	want := map[string]metrics.Rel{"q1": {"d1": 2}, "q2": {"d3": 1}}
	if !reflect.DeepEqual(s.Qrels, want) {
		t.Errorf("qrels = %v", s.Qrels)
	}
	if got := s.QueryIDs(); !reflect.DeepEqual(got, []string{"q1", "q2"}) {
		t.Errorf("ids = %v", got)
	}
}

func TestLoadBEIRNamesTheMissingFile(t *testing.T) {
	_, err := LoadBEIR("testdata/tiny", "dev")
	if err == nil || !strings.Contains(err.Error(), "dev.tsv") {
		t.Fatalf("err = %v, want it to name dev.tsv", err)
	}
}

func TestLoadBEIRLongLine(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("word ", 300_000)
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("corpus.jsonl", `{"_id":"d","text":"`+long+`"}`+"\n")
	write("queries.jsonl", `{"_id":"q","text":"word"}`+"\n")
	write("qrels/test.tsv", "query-id\tcorpus-id\tscore\nq\td\t1\n")
	s, err := LoadBEIR(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Docs["d"]) < len(long) {
		t.Errorf("long line cut to %d bytes", len(s.Docs["d"]))
	}
}
