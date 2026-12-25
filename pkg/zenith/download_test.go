package zenith

import (
	"bytes"
	"errors"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
)

// A checkout with its assets has nothing to download; a build without CGo has
// no use for the files. Neither touches the network.
func TestDownloadModelWithoutNetwork(t *testing.T) {
	var out bytes.Buffer
	err := DownloadModel(&out)
	switch {
	case localembedder.Available() != nil:
		if !errors.Is(err, ErrSemanticUnavailable) {
			t.Fatalf("without CGo: got %v, want ErrSemanticUnavailable", err)
		}
	case localembedder.Bundled():
		if err != nil || out.Len() != 0 {
			t.Fatalf("bundled: err=%v output=%q", err, out.String())
		}
	default:
		t.Skip("CGo build without bundled assets: DownloadModel would download")
	}
}
