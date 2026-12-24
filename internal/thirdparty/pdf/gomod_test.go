package pdf_test

import (
	"os"
	"regexp"
	"testing"
)

// `go install module/cmd@version` refuses a module whose go.mod has a replace
// directive, so this fork lives inside the module instead.
func TestGoModHasNoReplace(t *testing.T) {
	b, err := os.ReadFile("../../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^\s*replace\b`).Match(b) {
		t.Fatal("go.mod has a replace directive; go install ...@latest refuses such a module")
	}
}
