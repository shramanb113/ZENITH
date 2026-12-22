package zenith

import (
	"context"
	"strings"
	"testing"
)

// A model that reads 510 tokens gets parts of up to 400; a 254-token model
// keeps 200 (measured on restic code search, design/EVAL.md).
func TestDefaultPartSizeFollowsTheModelsWindow(t *testing.T) {
	for _, tc := range []struct{ budget, atMost, moreThan int }{
		{budget: 510, atMost: 400, moreThan: 200},
		{budget: 254, atMost: 200, moreThan: 100},
	} {
		e := newTokenEmbedder()
		e.budget = tc.budget
		db, err := Open(":memory:", WithEmbedder(e))
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Add(context.Background(), "doc", longText("w", 1200)); err != nil {
			t.Fatal(err)
		}
		longest := 0
		for _, in := range e.inputs {
			longest = max(longest, len(strings.Fields(in)))
		}
		if longest > tc.atMost || longest <= tc.moreThan {
			t.Errorf("budget %d: longest part %d words, want in (%d, %d]", tc.budget, longest, tc.moreThan, tc.atMost)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
