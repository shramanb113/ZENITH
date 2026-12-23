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

// The host in the index is the one that opens it, not the one just passed.
func TestMismatchHintForAnAPIIndexNamesTheRecordedHost(t *testing.T) {
	for name, c := range map[string]struct {
		passed, id  string
		want, never []string
	}{
		"another host passed": {
			"https://other.example/v1", "api:emb.internal:8080/m",
			[]string{"--embed-url <scheme>://emb.internal:8080", "--embed-allow-insecure-http"},
			[]string{"other.example", "https://emb.internal"},
		},
		"nothing passed": {
			"", "api:emb.internal/m",
			[]string{"--embed-url <scheme>://emb.internal", "--embed-allow-insecure-http"},
			[]string{"https://emb.internal"},
		},
		"the same host passed": {
			"http://h.test/openai", "api:h.test/m",
			[]string{"--embed-url http://h.test/openai "},
			[]string{"<scheme>"},
		},
		"the default host": {
			"", "api:api.openai.com/m",
			[]string{"--embedder api --embed-model m"},
			[]string{"<scheme>", "--embed-url"},
		},
		"userinfo and a query": {
			"https://user:s3cret@h.test/v1?key=qq7", "api:h.test/m",
			[]string{"--embed-url https://h.test/v1 "},
			[]string{"s3cret", "user:", "qq7"},
		},
	} {
		withTestCLIFlags(t)
		cliFlags.embedder, cliFlags.embedURL = "api", c.passed
		msg := remoteMismatchHint(c.id)
		for _, w := range c.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: no %q in:%s", name, w, msg)
			}
		}
		for _, n := range c.never {
			if strings.Contains(msg, n) {
				t.Errorf("%s: %q in:%s", name, n, msg)
			}
		}
	}

	withTestCLIFlags(t)
	cliFlags.embedder, cliFlags.ollamaURL = "ollama", "http://user:s3cret@h.test:11434"
	if msg := remoteMismatchHint("ollama:all-minilm"); strings.Contains(msg, "s3cret") {
		t.Errorf("ollama userinfo printed:%s", msg)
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
