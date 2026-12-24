package localembedder

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// Release builds set ZENITH_REQUIRE_BUNDLE: a module without the assets still
// compiles, so nothing else would stop a release from shipping without a model.
func TestAssetsBundled(t *testing.T) {
	if os.Getenv("ZENITH_REQUIRE_BUNDLE") == "" {
		t.Skip("set ZENITH_REQUIRE_BUNDLE=1 where the binary must carry the model")
	}
	if !Bundled() {
		t.Fatal("assets/ has no model or onnxruntime library; run: go run scripts/download_assets.go")
	}
}

// Without the assets the package builds and says how to get them.
func TestMissingAssetsAreExplained(t *testing.T) {
	if unavailable() != nil || Bundled() {
		t.Skip("needs a CGo build without assets")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	_, err := New()
	if !errors.Is(err, errNoAssets) || !strings.Contains(err.Error(), "cmd/zenith-assets") {
		t.Fatalf("New() = %v", err)
	}
}
