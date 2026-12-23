package zenith

import (
	"context"
	"hash/fnv"
	"math"
	"math/rand"
	"testing"
)

// cancelStrictEmbedder gives every text its own random direction but fails
// once its context is cancelled, as a real model call would.
type cancelStrictEmbedder struct{}

func (cancelStrictEmbedder) Dimensions() int { return 64 }
func (e cancelStrictEmbedder) Embed(ctx context.Context, t string) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return vecOf(t), nil
}
func (e cancelStrictEmbedder) EmbedBatch(ctx context.Context, ts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([][]float32, len(ts))
	for i, t := range ts {
		out[i] = vecOf(t)
	}
	return out, nil
}

func vecOf(text string) []float32 {
	h := fnv.New64a()
	h.Write([]byte(text))
	r := rand.New(rand.NewSource(int64(h.Sum64())))
	v := make([]float64, 64)
	var n float64
	for i := range v {
		v[i] = r.NormFloat64()
		n += v[i] * v[i]
	}
	out := make([]float32, 64)
	for i := range v {
		out[i] = float32(v[i] / math.Sqrt(n))
	}
	return out
}

// Calibration is measured once per DB. If the context of whichever call
// triggers it is already cancelled, the measurement must still succeed,
// otherwise relevance would stay uncalibrated for the DB's whole life.
func TestNoiseFloor_SurvivesACancelledTriggeringContext(t *testing.T) {
	db, err := Open(":memory:", WithEmbedder(cancelStrictEmbedder{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if !db.semantic {
		t.Skip("no embedding model in this build")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n, err := db.noiseFloor(ctx); err != nil || !n.Valid() {
		t.Fatal("a cancelled first context left relevance uncalibrated")
	}
}
