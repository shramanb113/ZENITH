package zenith_test

import (
	"errors"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestWithAPIEmbedderRefusesAKeyOverPlainHTTP(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithAPIEmbedder("http://example.test", "m", "k"))
	if !errors.Is(err, zenith.ErrInvalidOption) {
		t.Fatalf("Open = %v, %v; want ErrInvalidOption", db, err)
	}
	db, err = zenith.Open(":memory:", zenith.WithAPIEmbedder("http://example.test", "m", "k", zenith.AllowInsecureHTTP()))
	if err != nil {
		t.Fatalf("with the opt-in: %v", err)
	}
	db.Close()
}
