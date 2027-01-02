package zenith

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fileDB holds text files under the ids given, so that paths are the same on
// every machine.
func fileDB(t *testing.T, files map[string]string) *DB {
	t.Helper()
	db := openRetrieveDB(t)
	dir := t.TempDir()
	i := 0
	for _, id := range sortedKeys(files) {
		i++
		p := filepath.Join(dir, string(rune('a'+i))+".txt")
		if err := os.WriteFile(p, []byte(files[id]), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.AddFile(context.Background(), p, FileID(id), FileSource(id)); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func sortedKeys(m map[string]string) []string {
	keys := slices.Collect(maps.Keys(m))
	slices.Sort(keys)
	return keys
}

func switchFixture() map[string]string {
	filler := strings.Repeat("the server handles each request and writes a response to the client\n", 12)
	files := map[string]string{
		"pkg/net/serve.txt":    "server request response server request response zebra\n" + filler,
		"pkg/store/spread.txt": "server notes about the zebra\n" + filler + filler + filler + filler + "a quokka appears here\n",
		"pkg/walrus/main.txt":  "server request\n" + filler,
	}
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("pkg/other/f%02d.txt", i)] = fmt.Sprintf("server request response number %d\n", i) + filler
	}
	return files
}

var switchQueries = []string{"server request zebra quokka", "server request walrus", "response client"}

// With both switches off Retrieve returns what it returned before they existed:
// the hashes were recorded on the code without them.
func TestRetrieve_SwitchesOffUnchanged(t *testing.T) {
	db := fileDB(t, switchFixture())
	var got []string
	for _, q := range switchQueries {
		for _, budget := range []int{300, 2000} {
			pc, err := db.Retrieve(context.Background(), q, RetrieveOptions{MaxTokens: budget})
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256([]byte(pc.Text))
			got = append(got, fmt.Sprintf("%d %d %x", len(pc.Citations), pc.Tokens, sum[:8]))
		}
	}
	want := []string{"1 160 7d9547ae9bbaf543", "3 592 2c758fe95c8ee6cf", "1 217 311dca9d789f1216",
		"2 431 39ef76a8394b16b9", "1 214 f70bba2700b4854c", "1 214 f70bba2700b4854c"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// sources are the files Retrieve cites, best first.
func sources(t *testing.T, db *DB, query string, ro RetrieveOptions) []string {
	t.Helper()
	pc, err := db.Retrieve(context.Background(), query, ro)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range pc.Citations {
		out = append(out, c.Source)
	}
	return out
}

// FileTerms ranks a file by the rare query words anywhere in it or its path.
// The floor is off, so that only the order is tested.
func TestRetrieve_FileTerms(t *testing.T) {
	filler := strings.Repeat("the server handles each request and writes a response to the client\n", 12)
	files := map[string]string{
		// densely the common words and one rare one
		"pkg/net/serve.txt": "server request quokka server request quokka server request\n" + filler,
		// both rare words, far apart
		"pkg/store/spread.txt": filler + "about the zebra\n" + filler + filler + filler + "a quokka appears here\n",
		// the other holder of the second rare word
		"pkg/zoo/other.txt": filler + "a zebra\n",
		// the rare word only in the path
		"pkg/walrus/main.txt": "notes on a request\n" + filler,
	}
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("pkg/other/f%02d.txt", i)] = fmt.Sprintf("server request number %d\n", i) + filler
	}
	db := fileDB(t, files)
	off := RetrieveOptions{MinRelevance: -1}
	on := RetrieveOptions{MinRelevance: -1, FileTerms: 20}
	for query, want := range map[string]string{
		"server request zebra quokka": "pkg/store/spread.txt",
		"server request walrus":       "pkg/walrus/main.txt",
	} {
		before := sources(t, db, query, off)
		if len(before) == 0 || before[0] == want {
			t.Fatalf("fixture: %q without FileTerms already leads with %s: %v", query, want, before)
		}
		if got := sources(t, db, query, on); len(got) == 0 || got[0] != want {
			t.Errorf("%q: FileTerms cites %v, want %s first", query, got, want)
		}
		// The query cache keeps the two rankings apart.
		if got := sources(t, db, query, off); !slices.Equal(got, before) {
			t.Errorf("%q: off after on cites %v, want %v", query, got, before)
		}
	}
	if _, err := db.Retrieve(context.Background(), "x", RetrieveOptions{FileTerms: -1}); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("negative FileTerms: %v", err)
	}
}

// TailWords cuts the passages after the third shorter, so that more files fit,
// without the context growing.
func TestRetrieve_TailWords(t *testing.T) {
	filler := strings.Repeat("the server handles each request and writes a response to the client\n", 12)
	files := map[string]string{}
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("pkg/other/f%02d.txt", i)] = fmt.Sprintf("server request number %d\n", i) + filler
	}
	db := fileDB(t, files)
	retrieve := func(budget, tail int) PromptContext {
		pc, err := db.Retrieve(context.Background(), "server request", RetrieveOptions{
			MaxTokens: budget, TailWords: tail, DuplicateThreshold: -1})
		if err != nil {
			t.Fatal(err)
		}
		return pc
	}
	off, on := retrieve(1200, -1), retrieve(1200, 30)
	if len(off.Citations) < 4 || len(on.Citations) <= len(off.Citations) {
		t.Fatalf("cited %d files without TailWords and %d with it", len(off.Citations), len(on.Citations))
	}
	if on.Tokens > off.Tokens {
		t.Errorf("the context grew from %d to %d tokens", off.Tokens, on.Tokens)
	}
	for i := range 3 {
		if on.Citations[i].ID != off.Citations[i].ID || on.Citations[i].Text != off.Citations[i].Text {
			t.Errorf("passage %d changed", i+1)
		}
	}
	for _, c := range on.Citations[3:] {
		if n := len(strings.Fields(c.Text)); n > 30 {
			t.Errorf("%s has %d words, want at most 30", c.Source, n)
		}
		// The cited lines are those of the shorter cut.
		from, to := attrInt(c.Attrs, "_line"), attrInt(c.Attrs, "_line_end")
		if from == 0 || to-from != strings.Count(c.Text, "\n") {
			t.Errorf("%s: lines %d to %d cited for %q", c.Source, from, to, c.Text)
		}
	}
	if def := retrieve(1200, 0); def.Text != retrieve(1200, defaultTailWords).Text || len(def.Citations) <= len(off.Citations) {
		t.Errorf("the default cited %d files, without TailWords %d", len(def.Citations), len(off.Citations))
	}
	// With room for everything there is nothing to gain and nothing is cut.
	if a, b := retrieve(100000, -1), retrieve(100000, 30); a.Text != b.Text {
		t.Error("TailWords cut passages that all fitted")
	}
}

// tailRecorder keeps every text it is asked for.
type tailRecorder struct {
	markEmbedder
	mu    sync.Mutex
	texts []string
}

func (e *tailRecorder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	e.texts = append(e.texts, texts...)
	e.mu.Unlock()
	return e.markEmbedder.EmbedBatch(ctx, texts)
}

// TailWords cuts around the best stored sentence group and embeds no sentence
// for it, even when the group is longer than the cut.
func TestRetrieve_TailWordsEmbedsNothing(t *testing.T) {
	ctx := context.Background()
	text := filler(8) + targetSentence + " " + filler(8) // within PassageWords
	retrieve := func(tail int) PromptContext {
		emb := &tailRecorder{}
		db, err := Open(":memory:", WithEmbedder(emb), WithoutWordVectors(), WithQueryCacheSize(0))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for i := range 12 {
			if err := db.Add(ctx, fmt.Sprintf("doc%02d", i), text); err != nil {
				t.Fatal(err)
			}
		}
		emb.mu.Lock()
		emb.texts = nil
		emb.mu.Unlock()
		pc, err := db.Retrieve(ctx, "which gate code", RetrieveOptions{MaxTokens: 1300, TailWords: tail,
			DuplicateThreshold: -1, MinRelevance: -1, RelativeFloor: -1, EmptyBelow: -1})
		if err != nil {
			t.Fatal(err)
		}
		emb.mu.Lock()
		defer emb.mu.Unlock()
		if slices.Contains(emb.texts, targetSentence) {
			t.Errorf("TailWords %d: sentences were embedded", tail)
		}
		return pc
	}
	off := retrieve(-1)
	for _, tail := range []int{30, 60} {
		on := retrieve(tail)
		if len(off.Citations) < 4 || len(on.Citations) <= len(off.Citations) {
			t.Fatalf("TailWords %d: %d passages without it and %d with it", tail, len(off.Citations), len(on.Citations))
		}
		for _, c := range on.Citations[3:] {
			if n := len(strings.Fields(c.Text)); n > tail || !strings.Contains(c.Text, targetSentence) {
				t.Errorf("TailWords %d: %s cut to %d words: %q", tail, c.Source, n, c.Text)
			}
		}
	}
}

// A sentence that was read says more than the group it is in, and sources past
// the first trim are cut by the query's words.
func TestTailFocus(t *testing.T) {
	hits := hitsFor([2]string{"a#c0", ""}, [2]string{"b", ""}, [2]string{"c", ""}, [2]string{"a#c1", ""}, [2]string{"d", ""})
	group := storedRead{ok: true, span: [2]int{10, 40}}
	stored := []storedRead{group, {ok: true, whole: true}, group, group, {}}
	read := map[string][2]int{"a#c0": {12, 20}, "c": {12, 20}}
	got := tailFocus(hits, stored, read, 2)
	if want := map[string][2]int{"a#c0": {12, 20}, "a#c1": {10, 40}, "c": {12, 20}}; !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := tailFocus(hits, stored, read, -1); !maps.Equal(got, read) {
		t.Errorf("SentenceTrim off: %v, want the sentences read", got)
	}
}
