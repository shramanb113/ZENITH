//go:build !cgo

package zenith

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
)

// The keyword-only warning, and the error under WithRequireSemantic, must say
// why there is no model.
func TestKeywordOnlyReportsWhy(t *testing.T) {
	_, cause := localembedder.New()
	if cause == nil {
		t.Skip("a model loads")
	}
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if !strings.Contains(logs.String(), "error=") {
		t.Errorf("warning has no cause: %s", logs.String())
	}
	_, err = Open(":memory:", WithRequireSemantic())
	if !errors.Is(err, ErrSemanticUnavailable) || !strings.Contains(err.Error(), cause.Error()) {
		t.Errorf("err = %v, want the cause %v", err, cause)
	}
}

// Keyword-only is announced once at open; explained searches must not warn again.
func TestKeywordOnlyExplainStaysQuiet(t *testing.T) {
	if _, cause := localembedder.New(); cause == nil {
		t.Skip("a model loads")
	}
	ctx := context.Background()
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Add(ctx, "a", "kubernetes ingress returned 502"); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)
	for range 2 {
		res, err := db.Search(ctx, "kubernetes ingress", Explain())
		if err != nil || len(res) != 1 {
			t.Fatalf("want the keyword match, got %v, %v", res, err)
		}
	}
	if strings.Contains(logs.String(), "semantic signal unavailable") {
		t.Errorf("unexpected warning: %s", logs.String())
	}
}
