// Command notices writes the licences of everything linked into libzenith, or
// into the command named by -pkg, to be shipped beside what was built:
//
//	go run ./scripts/notices -o THIRD_PARTY_NOTICES.txt
//	go run ./scripts/notices -pkg ./cmd/zenith-mcp -o THIRD_PARTY_NOTICES.txt
//
// It fails when a Go dependency has no licence file, so a new dependency cannot
// ship without one. Run it from the repository root, on the platform the
// library was built on.
package main

import (
	_ "embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

//go:embed winpthreads.txt
var winpthreads string

//go:embed mingw-runtime.txt
var mingwRuntime string

const mit = `Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`

func main() {
	out := flag.String("o", "THIRD_PARTY_NOTICES.txt", "file to write")
	pkg := flag.String("pkg", "./cmd/libzenith", "package whose dependencies to list")
	flag.Parse()
	text, err := notices(*pkg)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, []byte(text), 0o644); err != nil {
		log.Fatal(err)
	}
}

func notices(pkg string) (string, error) {
	var b strings.Builder
	section := func(title, body string) {
		fmt.Fprintf(&b, "%s\n%s\n%s\n\n%s\n\n", strings.Repeat("=", 78), title, strings.Repeat("=", 78), strings.TrimSpace(body))
	}
	b.WriteString("This software includes the following third-party software.\n\n")

	section("ONNX Runtime (https://github.com/microsoft/onnxruntime)",
		"MIT License\n\nCopyright (c) Microsoft Corporation\n\n"+mit+
			"\nThe notices of the software ONNX Runtime itself includes are in ThirdPartyNotices.txt in that repository.")
	section("gte-small embedding model (https://huggingface.co/thenlper/gte-small)", "MIT License\n\n"+mit)

	goroot, err := goOutput("env", "GOROOT")
	if err != nil {
		return "", err
	}
	std, err := os.ReadFile(filepath.Join(strings.TrimSpace(goroot), "LICENSE"))
	if err != nil {
		return "", fmt.Errorf("the Go licence: %w", err)
	}
	section("Go runtime and standard library", string(std))

	mods, err := modules(pkg)
	if err != nil {
		return "", err
	}
	for _, m := range mods {
		body, err := licences(m.dir)
		if err != nil {
			return "", fmt.Errorf("%s: %w", m.path, err)
		}
		section(m.path+" "+m.version, body)
	}

	if runtime.GOOS == "windows" {
		section("MinGW-w64 runtime", mingwRuntime)
		section("winpthreads", winpthreads)
	}
	return b.String(), nil
}

type module struct{ path, version, dir string }

// modules lists the third-party modules linked into pkg.
func modules(pkg string) ([]module, error) {
	list, err := goOutput("list", "-deps", "-f", `{{with .Module}}{{if not .Main}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}`, pkg)
	if err != nil {
		return nil, err
	}
	seen := map[string]module{}
	for _, line := range strings.Split(list, "\n") {
		if f := strings.Split(strings.TrimSpace(line), "|"); len(f) == 3 {
			seen[f[0]] = module{f[0], f[1], f[2]}
		}
	}
	if len(seen) == 0 {
		return nil, fmt.Errorf("go list found no dependencies")
	}
	mods := make([]module, 0, len(seen))
	for _, m := range seen {
		mods = append(mods, m)
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].path < mods[j].path })
	return mods, nil
}

// licences joins the licence and notice files at the top of a module.
func licences(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, e := range entries {
		name := strings.ToUpper(e.Name())
		if e.IsDir() || !(strings.HasPrefix(name, "LICENSE") || strings.HasPrefix(name, "LICENCE") ||
			strings.HasPrefix(name, "COPYING") || strings.HasPrefix(name, "NOTICE")) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return "", err
		}
		parts = append(parts, strings.TrimSpace(string(data)))
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("no licence file in %s", dir)
	}
	return strings.Join(parts, "\n\n"), nil
}

func goOutput(args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	// The dependencies of the real build, which needs cgo.
	cmd.Env = append(os.Environ(), "CGO_ENABLED=1")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %w", args[0], err)
	}
	return string(out), nil
}
