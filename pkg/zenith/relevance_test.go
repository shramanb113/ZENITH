package zenith_test

import (
	"errors"
	"context"
	"hash/fnv"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// topicEmbedder gives unrelated texts random directions (cosine ~ 1/sqrt(d))
// and makes texts that share a topic word point partly the same way, like a
// real embedding model does, without needing one.
type topicEmbedder struct{ dims int }

func (e topicEmbedder) Dimensions() int { return e.dims }
func (e topicEmbedder) Embed(_ context.Context, t string) ([]float32, error) {
	return e.vec(t), nil
}
func (e topicEmbedder) EmbedBatch(_ context.Context, ts []string) ([][]float32, error) {
	out := make([][]float32, len(ts))
	for i, t := range ts {
		out[i] = e.vec(t)
	}
	return out, nil
}
func (e topicEmbedder) rand(seed string, scale float64, into []float64) {
	h := fnv.New64a()
	h.Write([]byte(seed))
	r := rand.New(rand.NewSource(int64(h.Sum64())))
	for i := range into {
		into[i] += scale * r.NormFloat64()
	}
}
func (e topicEmbedder) vec(text string) []float32 {
	v := make([]float64, e.dims)
	e.rand("text:"+text, 1, v)
	for _, w := range strings.Fields(strings.ToLower(text)) {
		if strings.HasPrefix(w, "topic") {
			e.rand("topic:"+w, 1.6, v) // shared direction for the same topic
		}
	}
	var n float64
	for _, x := range v {
		n += x * x
	}
	n = math.Sqrt(n)
	out := make([]float32, e.dims)
	for i, x := range v {
		out[i] = float32(x / n)
	}
	return out
}

func TestRelevance_KeywordHitIsConfidentAndUnrelatedHitsAreNot(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	db.Add(ctx, "k8s", "Kubernetes orchestrates containers across a cluster")
	db.Add(ctx, "tomato", "Slow roasting tomatoes concentrates their sweetness")
	rs, err := db.Search(ctx, "kubernetse cluster")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) == 0 || rs[0].ID != "k8s" || rs[0].Relevance < 0.5 {
		t.Fatalf("results = %+v", rs)
	}
	for _, r := range rs[1:] {
		if r.Relevance >= 0.5 {
			t.Errorf("%s has no keyword support yet reads %.2f relevant", r.ID, r.Relevance)
		}
	}
}

func TestRelevance_SemanticSupportIsJudgedAgainstTheModelsNoise(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithEmbedder(topicEmbedder{dims: 256}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	db.Add(ctx, "on-topic", "an answer about topicalpha subjects")
	for _, id := range []string{"b", "c", "d", "e", "f", "g"} {
		db.Add(ctx, id, "something unrelated about "+id+" entirely different matters")
	}
	rs, err := db.Search(ctx, "question regarding topicalpha", zenith.Limit(7))
	if err != nil {
		t.Fatal(err)
	}
	if rs[0].ID != "on-topic" || rs[0].Relevance < 0.9 {
		t.Fatalf("on-topic = %+v", rs[0])
	}
	for _, r := range rs[1:] {
		if r.Relevance >= 0.5 {
			t.Errorf("%s is unrelated but reads %.2f relevant", r.ID, r.Relevance)
		}
	}

	// A query with nothing on topic: nobody should look relevant, even though
	// a ranked list always has a "best" result.
	none, _ := db.Search(ctx, "zebra quantum lecture", zenith.Limit(7))
	for _, r := range none {
		if r.Relevance >= 0.5 {
			t.Errorf("hopeless query gave %s relevance %.2f", r.ID, r.Relevance)
		}
	}
}

func TestMinRelevance_DropsWeakResultsAndStillFillsTheLimit(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithEmbedder(topicEmbedder{dims: 256}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	db.Add(ctx, "yes1", "first answer on topicbeta ground")
	db.Add(ctx, "yes2", "second answer on topicbeta ground")
	for i := 0; i < 12; i++ {
		db.Add(ctx, "noise"+string(rune('a'+i)), "unrelated filler number "+string(rune('a'+i)))
	}
	all, _ := db.Search(ctx, "topicbeta question", zenith.Limit(5))
	if len(all) != 5 {
		t.Fatalf("without a floor: %d results", len(all))
	}
	good, err := db.Search(ctx, "topicbeta question", zenith.Limit(5), zenith.MinRelevance(0.5))
	if err != nil {
		t.Fatal(err)
	}
	if len(good) != 2 || good[0].Relevance < 0.5 || good[1].Relevance < 0.5 {
		t.Fatalf("with a floor: %+v", good)
	}
	if _, err := db.Search(ctx, "x", zenith.MinRelevance(1.5)); err == nil {
		t.Fatal("a floor outside 0..1 must be rejected")
	}
}

func TestWithoutRelevance_SkipsTheJudgement(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	db.Add(ctx, "a", "refund policy for returned items")

	with, _ := db.Search(ctx, "refund policy")
	if len(with) != 1 || with[0].Relevance <= 0 {
		t.Fatalf("default search must report relevance, got %+v", with)
	}
	without, err := db.Search(ctx, "refund policy", zenith.WithoutRelevance())
	if err != nil || len(without) != 1 || without[0].ID != "a" || without[0].Relevance != 0 {
		t.Fatalf("WithoutRelevance = %+v, %v; want the hit with relevance 0", without, err)
	}
	if _, err := db.Search(ctx, "refund", zenith.WithoutRelevance(), zenith.MinRelevance(0.5)); !errors.Is(err, zenith.ErrInvalidOption) {
		t.Fatalf("MinRelevance without relevance: err = %v, want ErrInvalidOption", err)
	}
}
