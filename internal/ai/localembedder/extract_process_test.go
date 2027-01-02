//go:build cgo

package localembedder

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/assetfetch"
)

const extractChildEnv = "ZENITH_TEST_EXTRACT_CHILD"

// Loading the model must not leave anything behind in the temp directory, and
// every process must share one copy of the runtime library. A process cannot
// delete a library it has loaded (Windows refuses), so this has to be checked
// across real processes: an older build wrote a new zenith-ort-*.dll on every
// start and could never remove it.
func TestNew_ProcessesShareOneRuntimeLibrary(t *testing.T) {
	if os.Getenv(extractChildEnv) != "" {
		e, err := New()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Embed(context.Background(), "hello"); err != nil {
			t.Fatal(err)
		}
		return
	}

	tmp, cache := t.TempDir(), t.TempDir()
	run := func() {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNew_ProcessesShareOneRuntimeLibrary$")
		cmd.Env = append(os.Environ(),
			extractChildEnv+"=1",
			"ZENITH_CACHE_DIR="+cache,
			"TMP="+tmp, "TEMP="+tmp, "TMPDIR="+tmp,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("child: %v\n%s", err, out)
		}
	}

	// Two processes racing to extract, then a later one finding the copy there.
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			run()
		}()
	}
	wg.Wait()
	run()

	if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) != 0 {
		t.Errorf("left in the temp directory: %v", left)
	}
	// Only a library compiled into the binary is extracted; a build without it
	// loads the one in ~/.zenith where it is.
	want := 0
	if embeddedAsset(assetfetch.LibName(runtime.GOOS)) != nil {
		want = 1
	}
	if libs, _ := filepath.Glob(filepath.Join(cache, "*")); len(libs) != want {
		t.Errorf("want %d extracted libraries, got %v", want, libs)
	}
}
