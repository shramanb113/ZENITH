package zenithui

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	res, err := (&http.Client{Jar: jar}).Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}

func TestStart_ServesAndStops(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Add(context.Background(), "a", "raft elects a leader"); err != nil {
		t.Fatal(err)
	}
	s, err := Start(Options{Databases: map[string]*zenith.DB{"notes": db}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.URL, "http://127.0.0.1:") {
		t.Fatalf("url %q", s.URL)
	}
	code, page := get(t, s.URL+"&c=notes&q=leader")
	if code != 200 || !strings.Contains(page, "notes") || !strings.Contains(page, "elects") {
		t.Fatalf("%d %s", code, page)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := http.Get(s.URL); err == nil {
		t.Error("still serving after Close")
	}
	if db.Count() != 1 {
		t.Error("the database was closed")
	}
}

func TestStart_CollectionsDir(t *testing.T) {
	s, err := Start(Options{CollectionsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if code, _ := get(t, s.URL); code != 200 {
		t.Fatal(code)
	}
}
