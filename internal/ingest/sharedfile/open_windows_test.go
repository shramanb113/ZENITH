package sharedfile

import (
	"path/filepath"
	"strings"
	"testing"
)

// A Windows without long path support (before build 15063) needs the \\?\ form,
// as os.Open gives it there.
func TestLongPath(t *testing.T) {
	long := strings.Repeat("a", 300)
	abs, err := filepath.Abs(long)
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		`C:\short.txt`:           `C:\short.txt`,
		`C:\dir\` + long:         `\\?\C:\dir\` + long,
		`C:/dir/./` + long:       `\\?\C:\dir\` + long,
		long:                     `\\?\` + abs,
		`\\server\share\` + long: `\\?\UNC\server\share\` + long,
		`\\?\C:\dir\` + long:     `\\?\C:\dir\` + long,
		`\\.\pipe\` + long:       `\\.\pipe\` + long,
	} {
		if got := longPath(in); got != want {
			t.Errorf("longPath(%.40q) = %.60q, want %.60q", in, got, want)
		}
	}
}
