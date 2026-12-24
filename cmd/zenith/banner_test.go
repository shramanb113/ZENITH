package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

// release.yml passes the tag ("v0.2.0") as the version.
func TestBannerShowsOneV(t *testing.T) {
	for _, ver := range []string{"v1.2.3", "1.2.3"} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		saved := os.Stdout
		os.Stdout = w
		printBanner(ver)
		os.Stdout = saved
		w.Close()
		out, _ := io.ReadAll(r)
		r.Close()
		if !strings.Contains(string(out), "v1.2.3") || strings.Contains(string(out), "vv") {
			t.Errorf("printBanner(%q) printed %q", ver, out)
		}
	}
}
