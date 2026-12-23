package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"

	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
)

// cliAPI is an OpenAI-compatible server recording the last Authorization.
func cliAPI(t *testing.T, broken *atomic.Bool) (url string, auth *atomic.Value) {
	t.Helper()
	auth = &atomic.Value{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		if broken != nil && broken.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var data []map[string]any
		for i := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": []float32{1, 2, 3}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	return srv.URL, auth
}

func useAPI(t *testing.T, url string) string {
	t.Helper()
	dir := withTestCLIFlags(t)
	t.Setenv("USERPROFILE", dir)
	cliFlags.embedder = "api"
	cliFlags.embedURL = url
	cliFlags.embedModel = "m"
	return dir
}

func TestEmbedderFlagsRejected(t *testing.T) {
	alog := activitylog.Open()
	defer alog.Close()
	for name, set := range map[string]func(){
		"a mistyped embedder":       func() { cliFlags.embedder = "olama" },
		"api without a model":       func() { cliFlags.embedder = "api" },
		"--model with a remote one": func() { cliFlags.embedder = "ollama"; cliFlags.model = "gte-small" },
		"--embed-model without api": func() { cliFlags.embedder = "ollama"; cliFlags.embedModel = "m" },
	} {
		withTestCLIFlags(t)
		cliFlags.embedModel, cliFlags.embedURL = "", ""
		set()
		if _, got, err := resolveEmbedder(alog); err == nil {
			t.Errorf("%s: silently used %q", name, got)
		}
	}
}

func TestAPIKeyComesFromTheEnvironmentOnly(t *testing.T) {
	url, auth := cliAPI(t, nil)
	dir := useAPI(t, url)
	t.Setenv("ZENITH_EMBED_API_KEY", "sk-from-env-123")
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(context.Background(), "a", "alpha"); err != nil {
		t.Fatal(err)
	}
	teardown()
	if got := auth.Load(); got != "Bearer sk-from-env-123" {
		t.Errorf("Authorization = %v", got)
	}
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			if b, rerr := os.ReadFile(p); rerr == nil && strings.Contains(string(b), "sk-from-env") {
				t.Errorf("the key was written to %s", p)
			}
		}
		return nil
	})
	cmd := &cobra.Command{}
	addEngineFlags(cmd)
	for _, name := range []string{"embed-url", "embed-model", "embed-query-prefix", "embed-doc-prefix"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("flag --%s missing", name)
		}
	}
	for _, name := range []string{"embed-key", "embed-api-key", "api-key"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("flag --%s must not exist", name)
		}
	}
}

func TestMismatchHintForRemoteIndex(t *testing.T) {
	url, _ := cliAPI(t, nil)
	useAPI(t, url)
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Add(context.Background(), "a", "alpha"); err != nil {
		t.Fatal(err)
	}
	teardown()

	cliFlags.embedder, cliFlags.embedURL, cliFlags.embedModel = "deterministic", "", ""
	_, _, _, err = buildDB()
	if err == nil || !strings.Contains(err.Error(), "--embedder api") {
		t.Errorf("err = %v, want a hint naming --embedder api", err)
	}
}

func TestIndexCommandFailsWhenTheModelDoes(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	url, _ := cliAPI(t, &broken)
	useAPI(t, url)
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := indexCmd.RunE(indexCmd, []string{src}); err == nil {
		t.Error("index succeeded with a refused key")
	}
	if _, err := os.Stat(cliFlags.dbPath); !os.IsNotExist(err) {
		t.Errorf("index file exists after the refusal (stat: %v)", err)
	}
}

func TestSidecarRemoteEmbedder(t *testing.T) {
	url, _ := cliAPI(t, nil)
	useAPI(t, url)
	emb, model, err := sidecarEmbedder("api", "")
	if err != nil || emb == nil || !strings.HasPrefix(model, "api:") {
		t.Errorf("sidecarEmbedder(api) = %v, %q, %v", emb, model, err)
	}
	cliFlags.embedURL, cliFlags.embedModel = "", ""
	if _, model, err := sidecarEmbedder("ollama", ""); err != nil || !strings.HasPrefix(model, "ollama:") {
		t.Errorf("sidecarEmbedder(ollama) = %q, %v", model, err)
	}
	if _, model, err := sidecarEmbedder("olama", ""); err == nil {
		t.Errorf("a mistyped embedder became %q", model)
	}
}
