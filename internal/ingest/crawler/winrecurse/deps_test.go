package winrecurse_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	module = "github.com/shramanb113/ZENITH"
	self   = module + "/internal/ingest/crawler/winrecurse"
)

// deps lists the packages of this module that pkg is built from on Windows,
// with the files of each.
func deps(t *testing.T, pkg string) map[string][]string {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", "-f",
		`{{.ImportPath}}|{{.Dir}}{{range .GoFiles}}|{{.}}{{end}}{{range .CgoFiles}}|{{.}}{{end}}`, module+pkg)
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %s: %v", pkg, err)
	}
	found := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if !strings.HasPrefix(f[0], module) {
			continue
		}
		for _, name := range f[2:] {
			found[f[0]] = append(found[f[0]], filepath.Join(f[1], name))
		}
	}
	return found
}

// go:linkname reaches into another module's internals. Programs that embed the
// library must not get it just by importing pkg/zenith.
func TestLibraryHasNoLinkname(t *testing.T) {
	got := deps(t, "/pkg/zenith")
	if len(got) < 5 {
		t.Fatalf("go list found too little: %v", got)
	}
	if _, has := got[self]; has {
		t.Errorf("pkg/zenith imports %s", self)
	}
	for pkg, files := range got {
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if slices.ContainsFunc(strings.Split(string(src), "\n"), func(l string) bool {
				return strings.HasPrefix(l, "//go:linkname ")
			}) {
				t.Errorf("%s (%s) uses go:linkname", pkg, filepath.Base(file))
			}
		}
	}
}

// The CLI is where folders are watched, so it is where the switch belongs.
func TestCLIImportsTheSwitch(t *testing.T) {
	if _, has := deps(t, "/cmd/zenith")[self]; !has {
		t.Errorf("cmd/zenith does not import %s", self)
	}
}
