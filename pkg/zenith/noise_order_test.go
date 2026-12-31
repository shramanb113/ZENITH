package zenith

import (
	"context"
	"fmt"
	"testing"
)

// Relevance is calibrated on a sample of the index. A fresh index lists its
// documents in no fixed order, and the sample must not follow it.
func TestCorpusNoiseStableOnAFreshIndex(t *testing.T) {
	ctx := context.Background()
	db, err := Open(":memory:", WithEmbedder(&groupEmbedder{}), WithoutWordVectors(), WithoutSentenceVectors())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for i := range maxCorpusSample + 500 {
		if err := db.Add(ctx, fmt.Sprintf("d%05d", i), groupedText(fmt.Sprintf("topic%d", i), 1)); err != nil {
			t.Fatal(err)
		}
	}
	first, err := db.measureCorpusNoise(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range 8 {
		got, err := db.measureCorpusNoise(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got != first {
			t.Fatalf("calibration changed with nothing written: %+v, then %+v", first, got)
		}
	}
}
