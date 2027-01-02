package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/autostart"
)

// sandbox keeps a command's files in a temporary home and restores every global
// the commands read.
func sandbox(t *testing.T) (home string, auto *fakeAutostart) {
	t.Helper()
	home = withTestCLIFlags(t)
	t.Setenv("ZENITH_KEY", "")
	auto = &fakeAutostart{}
	savedServe, savedInstall, savedDoctor, savedSetup := serveFlags, installFlags, doctorFlags, setupFlags
	savedAuto, savedExe, savedData := autostartFn, executableFn, dataDirFn
	t.Cleanup(func() {
		serveFlags, installFlags, doctorFlags, setupFlags = savedServe, savedInstall, savedDoctor, savedSetup
		autostartFn, executableFn, dataDirFn = savedAuto, savedExe, savedData
	})
	autostartFn = func() autostart.Manager { return auto }
	dataDirFn = func() string { return filepath.Join(home, ".zenith") }
	return home, auto
}

func TestDoctorReportsWhatIsWrong(t *testing.T) {
	// The model's runtime library stays loaded, so it must not be unpacked into
	// a directory the test has to delete.
	cache := os.Getenv("LocalAppData")
	home, auto := sandbox(t)
	t.Setenv("LocalAppData", cache)
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "a.txt"), "some indexed text")
	doctorFlags.db = filepath.Join(home, "none.db")
	doctorFlags.json = true

	report := func() map[string]string {
		var err error
		out := stdout(t, func() { err = runDoctor() })
		var r struct {
			Checks []struct{ Name, Status string }
		}
		if e := json.Unmarshal([]byte(out), &r); e != nil {
			t.Fatalf("not JSON: %v\n%s", e, out)
		}
		got := map[string]string{}
		for _, c := range r.Checks {
			got[c.Name] = c.Status
			if c.Status == "fail" && err == nil {
				t.Errorf("%s failed but doctor returned no error", c.Name)
			}
		}
		return got
	}
	got := report()
	if got["data dir"] != "ok" || got["index"] != "warn" || got["auto-start"] != "warn" || got["binary"] != "ok" {
		t.Errorf("fresh machine: %v", got)
	}

	runIndex(t, docs)
	auto.installed = true
	doctorFlags.db = cliFlags.dbPath
	got = report()
	if got["index"] != "ok" || got["auto-start"] != "ok" {
		t.Errorf("after indexing: %v", got)
	}

	doctorFlags.json = false
	out := stdout(t, func() { _ = runDoctor() })
	for _, want := range []string{"data dir", "index", "auto-start", "embedder"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
}

func TestInstallCopiesTheBinaryAndRegistersAutostart(t *testing.T) {
	home, auto := sandbox(t)
	// Not a real program: install must say it does not start, and never run us.
	src := filepath.Join(home, "build", "zenith.exe")
	writeFile(t, src, "stand-in binary")
	executableFn = func() (string, error) { return src, nil }
	installFlags.dir, installFlags.noPath, installFlags.autostart = filepath.Join(home, "bin"), true, true

	var err error
	out := stdout(t, func() { err = runInstall() })
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(installFlags.dir, binaryName())
	if b, err := os.ReadFile(dst); err != nil || string(b) != "stand-in binary" {
		t.Fatalf("installed copy: %q %v", b, err)
	}
	if !auto.installed || !strings.Contains(out, "auto-start registered") || !strings.Contains(out, "did not start") {
		t.Errorf("installed=%v\n%s", auto.installed, out)
	}
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	stdout(t, func() { err = runInstall() })
	if err == nil {
		t.Error("installing a missing binary succeeded")
	}
}

func TestSetupRemovesTheOldPythonSidecar(t *testing.T) {
	home, _ := sandbox(t)
	nerve := filepath.Join(home, ".zenith", "nerve")
	marker := filepath.Join(home, ".zenith", "migrated_v2")

	setupFlags.clean = false
	if out := stdout(t, func() { _ = runSetup() }); !strings.Contains(out, "nothing to install") {
		t.Errorf("setup: %s", out)
	}
	setupFlags.clean = true
	if out := stdout(t, func() { _ = runSetup() }); !strings.Contains(out, "nothing to clean") {
		t.Errorf("clean with no sidecar: %s", out)
	}
	writeFile(t, filepath.Join(nerve, "nerve.pid"), "not a pid")
	if out := stdout(t, func() { _ = runSetup() }); !strings.Contains(out, "Removed") {
		t.Errorf("clean: %s", out)
	}
	if _, err := os.Stat(nerve); !os.IsNotExist(err) {
		t.Error("sidecar directory left")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("no migration marker", err)
	}
	// autoMigrate runs once: with the marker it leaves a new directory alone.
	writeFile(t, filepath.Join(nerve, "x"), "x")
	autoMigrate()
	if _, err := os.Stat(nerve); err != nil {
		t.Error("ran twice", err)
	}
	os.Remove(marker)
	autoMigrate()
	if _, err := os.Stat(nerve); !os.IsNotExist(err) {
		t.Error("first run did not clean")
	}
	os.Remove(marker)
	autoMigrate()
	if _, err := os.Stat(marker); err != nil {
		t.Error("a machine without the sidecar is not marked done", err)
	}
}

func TestWatchlistCommands(t *testing.T) {
	home, _ := sandbox(t)
	dir := filepath.Join(home, "notes")
	writeFile(t, filepath.Join(dir, "a.txt"), "x")
	list := func() string {
		return stdout(t, func() {
			if err := watchListCmd.RunE(watchListCmd, nil); err != nil {
				t.Error(err)
			}
		})
	}
	if out := list(); !strings.Contains(out, "empty") {
		t.Errorf("list: %s", out)
	}
	stdout(t, func() {
		if err := watchAddCmd.RunE(watchAddCmd, []string{dir}); err != nil {
			t.Error(err)
		}
	})
	if out := list(); !strings.Contains(out, dir) {
		t.Errorf("list: %s", out)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	out := stdout(t, func() {
		if err := watchStartCmd.RunE(watchStartCmd, nil); err != nil {
			t.Error(err)
		}
	})
	if !strings.Contains(out, "skipping missing directory") || !strings.Contains(out, "No valid directories") {
		t.Errorf("start: %s", out)
	}
	stdout(t, func() {
		if err := watchRemoveCmd.RunE(watchRemoveCmd, []string{dir}); err != nil {
			t.Error(err)
		}
	})
	if out := list(); !strings.Contains(out, "empty") {
		t.Errorf("after remove: %s", out)
	}
}

// busy is an address something else already listens on.
func busy(t *testing.T) (string, string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return l.Addr().String(), port
}

func TestServeRefusesToStartBadly(t *testing.T) {
	home, _ := sandbox(t)
	addr, port := busy(t)
	run := func() (err error) {
		stdout(t, func() { err = serveCmd.RunE(serveCmd, nil) })
		return err
	}
	reset := func() {
		serveFlags.http, serveFlags.key, serveFlags.metricsAddr, serveFlags.synonyms = "", "", "", ""
		serveFlags.bind, serveFlags.port = "127.0.0.1", "0"
		serveFlags.corsOrigins, serveFlags.allowUnauthed, serveFlags.noCollections = nil, false, false
		serveFlags.collectionsDir = filepath.Join(home, "collections")
	}
	// Each refusal must be the first thing wrong: a start that got past it
	// would block, and the test would time out.
	for name, c := range map[string]struct {
		set  func()
		want string
	}{
		"gRPC port in use":      {func() { serveFlags.port = port }, "listen"},
		"open to the network":   {func() { serveFlags.bind = "0.0.0.0" }, "key"},
		"open HTTP":             {func() { serveFlags.http = "0.0.0.0:0" }, "key"},
		"CORS without HTTP":     {func() { serveFlags.corsOrigins = []string{"https://a.example"}; serveFlags.key = "k" }, "--http only"},
		"CORS without a key":    {func() { serveFlags.corsOrigins = []string{"https://a.example"}; serveFlags.http = addr }, "needs --key"},
		"open metrics":          {func() { serveFlags.metricsAddr = "0.0.0.0:0" }, "metrics-addr"},
		"HTTP port in use":      {func() { serveFlags.http = addr }, "listen"},
		"HTTP port, no storage": {func() { serveFlags.http = addr; serveFlags.noCollections = true }, "listen"},
		"open HTTP metrics":     {func() { serveFlags.http = addr; serveFlags.metricsAddr = "0.0.0.0:0" }, "metrics-addr"},
		"missing synonyms":      {func() { serveFlags.http = addr; serveFlags.synonyms = filepath.Join(home, "none") }, "synonyms"},
	} {
		reset()
		// A refused HTTP start leaves its collections open in this process.
		serveFlags.collectionsDir = t.TempDir()
		c.set()
		if err := run(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error about %q", name, err, c.want)
		}
	}
	// A synonyms file that loads gets as far as listening.
	reset()
	syn := filepath.Join(home, "synonyms.txt")
	writeFile(t, syn, "car -> automobile\n")
	serveFlags.http, serveFlags.synonyms, serveFlags.collectionsDir = addr, syn, t.TempDir()
	if err := run(); err == nil || !strings.Contains(err.Error(), "listen") {
		t.Errorf("with synonyms: %v", err)
	}
	// A refused start leaves the index free for the next one.
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "a.txt"), "text")
	runIndex(t, docs)
}

func TestMetricsListenerAndKey(t *testing.T) {
	if s, err := startMetrics("", "", false); s != nil || err != nil {
		t.Error("disabled", s, err)
	}
	s, err := startMetrics("127.0.0.1:0", "k", false)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	addr, _ := busy(t)
	if _, err := startMetrics(addr, "", false); err == nil {
		t.Error("listened on a busy port")
	}
	if !loopbackAddr("127.0.0.1:1") || loopbackAddr("10.0.0.1:1") || loopbackAddr("nonsense") {
		t.Error("loopbackAddr")
	}
	h := requireKey("secret", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	for header, want := range map[[2]string]int{
		{"X-Zenith-Key", "secret"}: 200, {"Authorization", "Bearer secret"}: 200,
		{"X-Zenith-Key", "wrong"}: 401, {"Accept", "*/*"}: 401,
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/metrics", nil)
		req.Header.Set(header[0], header[1])
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%v: %d", header, rec.Code)
		}
	}
}
