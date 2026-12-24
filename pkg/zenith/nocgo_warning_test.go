//go:build !cgo

package zenith

import (
	"bytes"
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
