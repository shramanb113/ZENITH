package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cliOllama(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		out := make([][]float32, len(req.Input))
		for i := range out {
			out[i] = []float32{1, 2, 3}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// An index built before nomic-embed-text got its prefixes is recorded as
// "ollama:nomic-embed-text", which no current flags reproduce by default. The
// hint must say to re-index, and the command it gives must work.
func TestMismatchHintForAnOldOllamaIndexSaysReindex(t *testing.T) {
	url := cliOllama(t)
	dir := withTestCLIFlags(t)
	t.Setenv("USERPROFILE", dir)
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	use := func(kind string, docPrefix *string) {
		cliFlags.embedder, cliFlags.ollamaURL, cliFlags.ollamaModel = kind, url, "nomic-embed-text"
		cliFlags.embedDocPrefix.v = docPrefix
	}
	none := ""
	use("ollama", &none) // records the identity an earlier version did
	if err := indexCmd.RunE(indexCmd, []string{src}); err != nil {
		t.Fatal(err)
	}

	for _, kind := range []string{"ollama", "deterministic"} {
		use(kind, nil)
		_, _, _, err := buildDB()
		if err == nil {
			t.Fatalf("%s: opened", kind)
		}
		msg := err.Error()
		for _, want := range []string{"re-index", "zenith index --db", "--embedder ollama --ollama-model nomic-embed-text"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: hint does not contain %q:%s", kind, want, msg)
			}
		}
		if strings.Contains(msg, "open it with") {
			t.Errorf("%s: hint sends the user back to a command that fails:%s", kind, msg)
		}
	}

	// Doing what it says works, and touches nothing of the user's that merely
	// starts with the same name.
	decoy := cliFlags.dbPath + "-sources"
	if err := os.Mkdir(decoy, 0o700); err != nil {
		t.Fatal(err)
	}
	wallpaper := cliFlags.dbPath + ".wallpaper"
	if err := os.WriteFile(wallpaper, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	use("ollama", nil)
	_, _, _, err := buildDB()
	moveAsideWhatTheHintNames(t, err.Error())
	for _, keep := range []string{decoy, wallpaper} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("the hint names %s, which is not part of the index", keep)
		}
	}
	use("ollama", nil)
	if err := indexCmd.RunE(indexCmd, []string{src}); err != nil {
		t.Fatal(err)
	}
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	if res, err := db.Search(context.Background(), "alpha"); err != nil || len(res) != 1 {
		t.Errorf("after re-indexing: %d results, %v", len(res), err)
	}
}

// moveAsideWhatTheHintNames renames every file the hint lists: one pattern per
// line, indented seven spaces, after "Move these files aside".
func moveAsideWhatTheHintNames(t *testing.T, msg string) {
	t.Helper()
	_, list, ok := strings.Cut(msg, "Move these files aside")
	if !ok {
		t.Fatalf("no file list in the hint:%s", msg)
	}
	moved := 0
	for _, line := range strings.Split(list, "\n")[1:] {
		pattern, ok := strings.CutPrefix(line, "       ")
		if !ok {
			break
		}
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if err := os.Rename(f, filepath.Join(filepath.Dir(f), "aside-"+filepath.Base(f))); err != nil {
				t.Fatal(err)
			}
			moved++
		}
	}
	if moved == 0 {
		t.Fatalf("the listed files do not exist:%s", msg)
	}
}

// The advice costs data, so it has to say what and how.
func TestMismatchHintWarnsBeforeReindexing(t *testing.T) {
	withTestCLIFlags(t)
	cliFlags.embedder = "ollama"
	msg := remoteMismatchHint("ollama:nomic-embed-text")
	for _, want := range []string{
		"Stop anything", "lost", "txn add", "MCP", "HTTP", "--attr",
		cliFlags.dbPath + ".seg-*", cliFlags.dbPath + ".wal.old-*", cliFlags.dbPath + ".ann",
		cliFlags.dbPath + ".filehashes.json", cliFlags.fstPath,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("hint does not contain %q:%s", want, msg)
		}
	}
	if strings.Contains(msg, "Delete the files") || strings.Contains(msg, "start with") {
		t.Errorf("hint still says to delete by prefix:%s", msg)
	}
}

// A model that takes no document prefix can simply be named again.
func TestMismatchHintNamesTheModelToReopenWith(t *testing.T) {
	url := cliOllama(t)
	dir := withTestCLIFlags(t)
	t.Setenv("USERPROFILE", dir)
	cliFlags.embedder, cliFlags.ollamaURL, cliFlags.ollamaModel = "ollama", url, "all-minilm"
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(context.Background(), "a", "alpha"); err != nil {
		t.Fatal(err)
	}
	teardown()

	cliFlags.embedder = "deterministic"
	_, _, _, err = buildDB()
	if err == nil || !strings.Contains(err.Error(), "open it with --embedder ollama --ollama-model all-minilm") {
		t.Errorf("err = %v", err)
	}
}
