package zenith

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

// queryCounter counts how often each text is embedded as a query.
type queryCounter struct {
	markEmbedder
	mu     sync.Mutex
	byText map[string]int
}

func (e *queryCounter) EmbedQuery(_ context.Context, text string) ([]float32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.byText[text]++
	return markVector(text), nil
}

// A Retrieve embeds the query once, and the text relevance is judged on once
// when that differs, for a model queried under the lock (the built-in one) as
// for one queried ahead of it, with no cache to hide a repeat.
func TestRetrieve_EmbedsQueryOnce(t *testing.T) {
	ctx := context.Background()
	const query = "which gate code"
	long := filler(30) + targetSentence + " " + filler(30)
	for _, docs := range []int{1, minCorpusDocs + 5} {
		var answers []PromptContext
		for _, ahead := range []bool{true, false} {
			emb := &queryCounter{byText: map[string]int{}}
			db, err := Open(":memory:", WithEmbedder(emb), WithoutWordVectors(), WithQueryCacheSize(0))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.ahead = ahead
			if err := db.Add(ctx, "doc", "gate "+long); err != nil {
				t.Fatal(err)
			}
			for i := 1; i < docs; i++ {
				if err := db.Add(ctx, fmt.Sprintf("other%d", i), "gate "+filler(3)); err != nil {
					t.Fatal(err)
				}
			}
			judged := db.judgedQuery(query)
			if docs >= minCorpusDocs && judged == query {
				t.Fatal("the judged text does not differ")
			}
			// The first call also measures the noise floor.
			if _, err := db.Retrieve(ctx, query, RetrieveOptions{}); err != nil {
				t.Fatal(err)
			}
			clear(emb.byText)
			pc, err := db.Retrieve(ctx, query, RetrieveOptions{})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]int{query: 1}
			if judged != query {
				want[judged] = 1
			}
			if !reflect.DeepEqual(emb.byText, want) {
				t.Errorf("docs %d, ahead %v: embedded %v, want %v", docs, ahead, emb.byText, want)
			}
			answers = append(answers, pc)
		}
		if !reflect.DeepEqual(answers[0], answers[1]) {
			t.Errorf("docs %d: the answers differ:\n%+v\n%+v", docs, answers[0], answers[1])
		}
	}
}
