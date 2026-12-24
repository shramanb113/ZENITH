package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/autostart"
	"github.com/spf13/cobra"
)

// runWatchInstall runs `watch install` with flags against a fake autostart, so
// nothing is registered on this machine.
func runWatchInstall(t *testing.T, flags ...string) (*fakeAutostart, error) {
	t.Helper()
	fake := &fakeAutostart{}
	orig := autostartFn
	autostartFn = func() autostart.Manager { return fake }
	t.Cleanup(func() { autostartFn = orig })

	cmd := &cobra.Command{Use: "install"}
	addEngineFlags(cmd)
	if err := cmd.ParseFlags(flags); err != nil {
		t.Fatal(err)
	}
	return fake, watchInstallCmd.RunE(cmd, nil)
}

func TestWatchInstallCarriesTheEmbedderFlags(t *testing.T) {
	withTestCLIFlags(t)
	const key = "sk-secret-do-not-write"
	t.Setenv(apiKeyEnv, key)
	db := filepath.Join(t.TempDir(), "my index.db")

	fake, err := runWatchInstall(t, "--db", db, "--embedder", "api", "--embed-model", "m",
		"--embed-url", "https://example.test/v1", "--embed-query-prefix", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--db=" + db, "--embed-model=m", "--embed-query-prefix=",
		"--embed-url=https://example.test/v1", "--embedder=api"}
	if !slices.Equal(fake.args, want) {
		t.Errorf("args = %q\nwant  %q", fake.args, want)
	}
	if strings.Contains(strings.Join(fake.args, " "), key) {
		t.Error("the API key is in the command")
	}
}

func TestWatchInstallMakesPathsAbsolute(t *testing.T) {
	withTestCLIFlags(t)
	fake, err := runWatchInstall(t, "--db", "rel.db")
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs("rel.db")
	if want := []string{"--db=" + abs}; !slices.Equal(fake.args, want) {
		t.Errorf("args = %q, want %q", fake.args, want)
	}
}

func TestWatchInstallRefusesSecretsAndWrongEmbedders(t *testing.T) {
	url := cliOllama(t)
	dir := withTestCLIFlags(t)
	t.Setenv("USERPROFILE", dir)
	t.Setenv(apiKeyEnv, "sk-secret-do-not-write")

	for _, flags := range [][]string{
		{"--embedder", "api", "--embed-model", "m", "--embed-url", "https://u:p@example.test"},
		{"--embedder", "api", "--embed-model", "sk-secret-do-not-write"},
		{"--query-cache-redis-addr", "u:p@localhost:6379"},
		{"--ollama-url", "http://u:p@localhost:11434"},
	} {
		fake, err := runWatchInstall(t, flags...)
		if err == nil && strings.Contains(strings.Join(fake.args, " "), "u:p") {
			t.Errorf("%q: secret installed: %q", flags, fake.args)
		}
		if err == nil && flags[0] != "--ollama-url" {
			t.Errorf("%q: installed %q", flags, fake.args)
		}
	}

	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("alpha"), 0o600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "o.db")
	cliFlags.dbPath, cliFlags.embedder, cliFlags.ollamaURL, cliFlags.ollamaModel = db, "ollama", url, "nomic-embed-text"
	if err := indexCmd.RunE(indexCmd, []string{src}); err != nil {
		t.Fatal(err)
	}
	fake, err := runWatchInstall(t, "--db", db)
	if err == nil || fake.installed || !strings.Contains(err.Error(), "--embedder ollama") {
		t.Errorf("install without flags on an Ollama index: installed=%v err=%v", fake.installed, err)
	}
	if _, err := runWatchInstall(t, "--db", db, "--embedder", "ollama", "--ollama-url", url); err != nil {
		t.Errorf("matching flags: %v", err)
	}
}
