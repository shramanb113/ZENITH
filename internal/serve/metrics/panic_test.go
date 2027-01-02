package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// A scrape collects on goroutines of its own.
func TestAPanickingDocumentCountDoesNotEndTheScrape(t *testing.T) {
	old := Registry
	Registry = prometheus.NewRegistry()
	t.Cleanup(func() { Registry = old })
	RegisterIndexDocuments(func() float64 { panic("count") })
	if _, err := Registry.Gather(); err != nil {
		t.Fatal(err)
	}
}
