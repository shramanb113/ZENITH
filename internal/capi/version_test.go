package capi_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/capi"
)

// An unstamped build must report the version of the packages that ship it, and
// bindings.yml must stamp the release version.
func TestVersionMatchesPackages(t *testing.T) {
	for file, pattern := range map[string]string{
		"../../bindings/node/package.json":     `"version":\s*"([^"]+)"`,
		"../../bindings/python/pyproject.toml": `(?m)^version\s*=\s*"([^"]+)"`,
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(pattern).FindSubmatch(b)
		if m == nil || string(m[1]) != capi.Version {
			t.Errorf("%s has version %q, capi.Version is %q", file, m, capi.Version)
		}
	}
	workflow, err := os.ReadFile("../../.github/workflows/bindings.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(workflow), "-X github.com/shramanb113/ZENITH/internal/capi.Version=") {
		t.Error("bindings.yml does not stamp capi.Version")
	}
}
