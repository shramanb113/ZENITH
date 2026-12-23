package zenith

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
)

func TestSearch_MinMaxFusion(t *testing.T) {
	ctx := context.Background()
	db := groupedDB(t)
	query := "needle0 needle1 needle2"
	plain := resultIDs(t, db, query)
	// The query cache is on: each alpha must have its own entry.
	keyword := resultIDs(t, db, query, WithMinMaxFusion(0))
	vector := resultIDs(t, db, query, WithMinMaxFusion(1))
	if slices.Equal(keyword, vector) {
		t.Errorf("alpha 0 and 1 rank the same: %v", keyword)
	}
	if again := resultIDs(t, db, query); !slices.Equal(again, plain) {
		t.Errorf("RRF after min-max: %v, want %v", again, plain)
	}
	pc, err := db.Retrieve(ctx, query, RetrieveOptions{MinRelevance: -1}, WithMinMaxFusion(0.5), GroupFiles())
	if err != nil || len(pc.Citations) == 0 {
		t.Errorf("Retrieve: %+v, %v", pc.Citations, err)
	}
	for _, bad := range []float64{-0.1, 1.1, math.NaN()} {
		if _, err := db.Search(ctx, query, WithMinMaxFusion(bad)); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("alpha %v: err = %v", bad, err)
		}
	}
}
