package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestDoctor_ReportsOldLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zenith.db")
	db, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(context.Background(), "f#c0", "an old passage", zenith.Attrs{"source": "f"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	c, ok := hasCheck(layoutChecks(path, zenith.WithBM25Only()), "layout")
	if !ok || c.ok || !c.warn || !strings.Contains(c.msg, "1 of 1") || !strings.Contains(c.fix, "zenith index") {
		t.Fatalf("doctor on an old layout: found %v, %+v", ok, c)
	}
}
