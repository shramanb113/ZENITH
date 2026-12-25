package relevance_test

import (
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/relevance"
)

// A model that prefixes the two sides differently gives queries and documents a
// different background similarity from documents among themselves.
func TestCalibrate_MeasuresQueryAgainstDocument(t *testing.T) {
	side := func(second float32) func([]string) ([][]float32, error) {
		return func(texts []string) ([][]float32, error) {
			out := make([][]float32, len(texts))
			for i := range out {
				// A shared first component, plus one of the text's own.
				v := make([]float32, 2+len(texts))
				v[0], v[1] = 1, second
				v[2+i] = 1 + float32(i)/100
				out[i] = v
			}
			return out, nil
		}
	}
	same, err := relevance.Calibrate(side(1), side(1))
	if err != nil {
		t.Fatal(err)
	}
	asym, err := relevance.Calibrate(side(1), side(-0.5))
	if err != nil {
		t.Fatal(err)
	}
	if asym.Mean > same.Mean-0.2 {
		t.Errorf("noise ignores the query side: query-document %.3f, document-document %.3f", asym.Mean, same.Mean)
	}
}
