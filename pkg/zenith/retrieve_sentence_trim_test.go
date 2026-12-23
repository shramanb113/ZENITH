package zenith

import (
	"context"
	"strings"
	"testing"
)

// topicEmbedder places a text by the share of its words that are about one
// topic, so that a question and a sentence can agree in meaning without
// sharing a word.
type topicEmbedder struct{ topic map[string]bool }

func (e topicEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	words := strings.Fields(strings.ToLower(text))
	on := 0
	for _, w := range words {
		if e.topic[strings.Trim(w, ".,?!")] {
			on++
		}
	}
	share := float32(on) / float32(max(1, len(words)))
	return []float32{share, 1 - share, 0.05}, nil
}

func (e topicEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i], _ = e.Embed(ctx, t)
	}
	return out, nil
}

func (topicEmbedder) Dimensions() int { return 3 }

// A paraphrased question shares no word with the sentence that answers it, so
// the keyword window returns the opening of a long passage; SentenceTrim cuts
// around the sentence closest in meaning instead.
func TestRetrieve_SentenceTrim(t *testing.T) {
	ctx := context.Background()
	emb := topicEmbedder{topic: map[string]bool{"warm": true, "tank": true, "pets": true,
		"aquarium": true, "heater": true, "angelfish": true, "degrees": true}}
	db, err := Open(":memory:", WithEmbedder(emb), WithoutWordVectors())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	filler := strings.Repeat("The committee met on Tuesday and agreed the minutes of the last meeting without changes. ", 5)
	fact := "The aquarium heater stays at twenty-five degrees for the angelfish."
	// Off centre: with no query word in the text, the keyword window is the
	// middle one.
	if err := db.Add(ctx, "notes", filler+fact+" "+filler+filler+filler); err != nil {
		t.Fatal(err)
	}
	const query = "how warm should my pets tank be" // no word of the document
	for _, c := range []struct {
		name string
		ro   RetrieveOptions
		want bool
	}{
		{"keyword window", RetrieveOptions{MinRelevance: -1, PassageWords: 60, SentenceTrim: -1, SentenceRank: -1}, false},
		{"sentence window by default", RetrieveOptions{MinRelevance: -1, PassageWords: 60}, true},
		{"sentence window, rank off", RetrieveOptions{MinRelevance: -1, PassageWords: 60, SentenceTrim: 5, SentenceRank: -1}, true},
		{"rank alone does not cut by sentence", RetrieveOptions{MinRelevance: -1, PassageWords: 60, SentenceTrim: -1}, false},
	} {
		pc, err := db.Retrieve(ctx, query, c.ro)
		if err != nil {
			t.Fatal(err)
		}
		if len(pc.Citations) != 1 {
			t.Fatalf("%s: %d citations, want 1", c.name, len(pc.Citations))
		}
		if got := strings.Contains(pc.Text, fact); got != c.want {
			t.Errorf("%s: context holds the fact = %v, want %v:\n%s", c.name, got, c.want, pc.Text)
		}
		// One word is the "[1]" prefix.
		if n := len(strings.Fields(pc.Text)) - 1; n > 60 {
			t.Errorf("%s: passage of %d words, over 60", c.name, n)
		}
	}
}
