package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startUI runs the command on a free port and returns the address it opened,
// what it printed, and a way to stop it.
func startUI(t *testing.T, o uiOptions) (string, *strings.Builder, func()) {
	t.Helper()
	opened := make(chan string, 1)
	o.open = func(url string) error { opened <- url; return nil }
	var out strings.Builder
	o.out = &out
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runUI(ctx, o) }()
	stop := func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("runUI: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("runUI did not stop")
		}
	}
	select {
	case url := <-opened:
		return url, &out, stop
	case err := <-done:
		t.Fatalf("runUI ended at once: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("no address was opened")
	}
	return "", nil, nil
}

func TestUI_ServesOnLoopbackUntilStopped(t *testing.T) {
	dir := withTestCLIFlags(t)
	cliFlags.embedder = "deterministic"
	url, out, stop := startUI(t, uiOptions{port: "0", collections: filepath.Join(dir, "collections")})
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Errorf("opened %q", url)
	}
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), "Add folder") || !strings.Contains(string(body), "Keyword search only") {
		t.Errorf("status %d: %s", res.StatusCode, body)
	}
	stop()
	if !strings.Contains(out.String(), url) {
		t.Errorf("the address was not printed: %q", out.String())
	}
	if _, err := http.Get(url); err == nil {
		t.Error("still serving after it was stopped")
	}
}

func TestUI_NoOpenAndAFailingBrowser(t *testing.T) {
	dir := withTestCLIFlags(t)
	cliFlags.embedder = "deterministic"
	// A browser that cannot be started does not stop the server.
	ctx, cancel := context.WithCancel(context.Background())
	var out strings.Builder
	err := runUI(ctx, uiOptions{port: "0", collections: filepath.Join(dir, "collections"), out: &out,
		open: func(string) error { cancel(); return os.ErrNotExist }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	err = runUI(ctx, uiOptions{port: "0", collections: filepath.Join(dir, "collections"), out: &out, noOpen: true,
		open: func(string) error { t.Error("opened a browser with --no-open"); return nil }})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUI_Errors(t *testing.T) {
	dir := withTestCLIFlags(t)
	cliFlags.embedder = "deterministic"
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	_, busy, _ := net.SplitHostPort(lis.Addr().String())
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(o uiOptions) error {
		o.out, o.noOpen = io.Discard, true
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return runUI(ctx, o)
	}
	if err := run(uiOptions{port: busy, collections: filepath.Join(dir, "c")}); err == nil || !strings.Contains(err.Error(), "--port") {
		t.Errorf("busy port: %v", err)
	}
	if err := run(uiOptions{port: "0", collections: filepath.Join(file, "under")}); err == nil {
		t.Error("collections under a file: no error")
	}
	cliFlags.embedder = "nonsense"
	if err := run(uiOptions{port: "0", collections: filepath.Join(dir, "c")}); err == nil {
		t.Error("unknown embedder: no error")
	}
}

func TestUI_Command(t *testing.T) {
	for _, name := range []string{"port", "collections-dir", "no-open", "embedder", "model"} {
		if f := uiCmd.Flags().Lookup(name); f == nil || f.Hidden {
			t.Errorf("zenith ui has no --%s", name)
		}
	}
	if f := uiCmd.Flags().Lookup("db"); f != nil && !f.Hidden {
		t.Error("--db is offered, and would be ignored")
	}
}

func TestBrowserCommand(t *testing.T) {
	const url = "http://127.0.0.1:7710/"
	for goos, want := range map[string]string{
		"windows": "rundll32 url.dll,FileProtocolHandler " + url,
		"darwin":  "open " + url,
		"linux":   "xdg-open " + url,
	} {
		name, args := browserCommand(goos, url)
		if got := strings.Join(append([]string{name}, args...), " "); got != want {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}

func TestUI_RunsAsACommand(t *testing.T) {
	dir := withTestCLIFlags(t)
	cliFlags.embedder = "deterministic"
	saved := uiFlags
	t.Cleanup(func() { uiFlags = saved; uiCmd.SetContext(context.Background()); uiCmd.SetOut(nil) })
	uiFlags = uiOptions{port: "0", collections: filepath.Join(dir, "collections"), noOpen: true}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out strings.Builder
	uiCmd.SetContext(ctx)
	uiCmd.SetOut(&out)
	if err := uiCmd.RunE(uiCmd, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "http://127.0.0.1:") {
		t.Errorf("printed %q", out.String())
	}
}

// With nothing on PATH the browser cannot be started, and that is reported.
func TestOpenBrowser_NoProgram(t *testing.T) {
	t.Setenv("PATH", "")
	if err := openBrowser("http://127.0.0.1:1/"); err == nil {
		t.Error("no error")
	}
}
