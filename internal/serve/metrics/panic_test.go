package metrics

import "testing"

// A scrape collects on goroutines of its own.
func TestAPanickingDocumentCountDoesNotEndTheScrape(t *testing.T) {
	RegisterIndexDocuments(func() float64 { panic("count") })
	if _, err := Registry.Gather(); err != nil {
		t.Fatal(err)
	}
}
