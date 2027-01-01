package zenith

import (
	"context"
	"hash/fnv"
	"strings"
	"testing"
)

// dilutedEmbedder models what a passage vector does to one sentence that
// answers: alone it is close to the query, among other sentences it is further
// than a passage vaguely on the subject.
type dilutedEmbedder struct{}

func dilutedVector(text string) []float32 {
	v := make([]float32, 4096)
	switch {
	case text == "which gate code":
		v[0] = 1
	case strings.Contains(text, "TARGET") && len(strings.Fields(text)) <= 8:
		v[0], v[1] = 1, 0.05
	case strings.Contains(text, "TARGET"):
		v[0], v[2] = 1, 1
	case strings.Contains(text, "VAGUE"):
		v[0], v[3] = 1, 0.6
	default:
		h := fnv.New32a()
		h.Write([]byte(text))
		// Unrelated texts differ a little in how close they are, or the noise
		// floor cannot be measured and no passage has any relevance.
		v[0], v[4+h.Sum32()%4092] = 0.05+float32(h.Sum32()%97)/1000, 1
	}
	return v
}

func (dilutedEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	return dilutedVector(text), nil
}

func (dilutedEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = dilutedVector(t)
	}
	return out, nil
}

func (dilutedEmbedder) Dimensions() int { return 4096 }

// The search ranks a source once, as the passage that reads best whole. With
// default options the passage of that source holding the best sentence still
// takes its place.
func TestRetrieve_SiblingPassageWithTheBestSentenceIsKept(t *testing.T) {
	ctx := context.Background()
	db, err := Open(":memory:", WithEmbedder(dilutedEmbedder{}), WithoutWordVectors())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for id, text := range map[string]string{
		"s#c0": "The VAGUE note on which gate code applies. " + filler(30),
		"s#c1": filler(30) + targetSentence + " " + filler(30),
	} {
		if err := db.AddWithAttrs(ctx, id, text, Attrs{"source": "s"}); err != nil {
			t.Fatal(err)
		}
	}
	// The search alone prefers the other passage.
	res, err := db.Search(ctx, "which gate code", GroupFiles())
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].ID != "s#c0" {
		t.Fatalf("search returned %+v, want the source once, as s#c0", res)
	}
	pc, err := db.Retrieve(ctx, "which gate code", RetrieveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.Citations) != 1 || pc.Citations[0].ID != "s#c1" || !strings.Contains(pc.Text, targetSentence) {
		t.Errorf("citations %+v, want only s#c1:\n%s", pc.Citations, pc.Text)
	}
}

// A code file gets no extra passages: Retrieve keeps the one the search ranked.
func TestRetrieve_CodeFileKeepsThePassageTheSearchRanked(t *testing.T) {
	ctx := context.Background()
	db, err := Open(":memory:", WithEmbedder(dilutedEmbedder{}), WithoutWordVectors())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for id, text := range map[string]string{
		"s.go#c0": "The VAGUE note on which gate code applies. " + filler(30),
		"s.go#c1": filler(30) + targetSentence + " " + filler(30),
	} {
		if err := db.AddWithAttrs(ctx, id, text, Attrs{"source": "s.go"}); err != nil {
			t.Fatal(err)
		}
	}
	// The search alone prefers the other passage.
	res, err := db.Search(ctx, "which gate code", GroupFiles())
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].ID != "s.go#c0" {
		t.Fatalf("search returned %+v, want the source once, as s#c0", res)
	}
	pc, err := db.Retrieve(ctx, "which gate code", RetrieveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(pc.Citations) != 1 || pc.Citations[0].ID != "s.go#c0" {
		t.Errorf("citations %+v, want only s#c1:\n%s", pc.Citations, pc.Text)
	}
}
