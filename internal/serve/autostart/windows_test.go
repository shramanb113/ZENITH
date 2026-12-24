//go:build windows

package autostart

import (
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

// Windows' own parser must give back what was installed.
func TestTaskRunQuotesArguments(t *testing.T) {
	exe := `C:\Program Files\zenith\zenith.exe`
	args := []string{"--embedder=ollama", `--embed-doc-prefix=a "b" c\ `, "--embed-query-prefix=", `--db=C:\a b\z.db`}
	got, err := windows.DecomposeCommandLine(taskRun(exe, args))
	if err != nil {
		t.Fatal(err)
	}
	if want := append([]string{exe, "watch", "start"}, args...); !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}
