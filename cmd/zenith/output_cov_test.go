package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// stdout returns what fn printed.
func stdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	fn()
	w.Close()
	return <-done
}

func TestWhereAndFilterSelectAttributes(t *testing.T) {
	f, ok, err := buildFilter([]string{"tenant=acme", "year>=2020", "year<=2022", "draft!=true"},
		`{"op":"exists","field":"year"}`)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, c := range []struct {
		attrs zenith.Attrs
		want  bool
	}{
		{zenith.Attrs{"tenant": "acme", "year": 2021}, true},
		{zenith.Attrs{"tenant": "acme", "year": 2019}, false},
		{zenith.Attrs{"tenant": "acme", "year": 2023}, false},
		{zenith.Attrs{"tenant": "acme", "year": 2021, "draft": true}, false},
		{zenith.Attrs{"tenant": "other", "year": 2021}, false},
	} {
		if got := f.Matches(c.attrs); got != c.want {
			t.Errorf("%v = %v", c.attrs, got)
		}
	}
	if _, ok, err := buildFilter(nil, "  "); ok || err != nil {
		t.Error("no condition is no filter", ok, err)
	}
	if f, ok, err := buildFilter([]string{"a=1"}, ""); err != nil || !ok || !f.Matches(zenith.Attrs{"a": 1}) {
		t.Error("one condition", ok, err)
	}
	for _, bad := range []struct{ where, filter string }{
		{"novalue", ""}, {"=x", ""}, {"a=", ""}, {"a>=text", ""}, {"", "{"},
	} {
		var where []string
		if bad.where != "" {
			where = []string{bad.where}
		}
		if _, _, err := buildFilter(where, bad.filter); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestExplainAndFacetOutput(t *testing.T) {
	out := stdout(t, func() {
		printExplain(&zenith.Signals{RerankSkipped: true, Lexical: 1.5, Semantic: 0.25, Terms: []zenith.TermMatch{
			{Term: "car", Matched: "auto", Synonym: true},
			{Term: "refnd", Matched: "refund", Dist: 1},
			{Term: "window", Matched: "window"},
		}})
		printExplain(&zenith.Signals{})
		printFacets(nil, nil)
		printFacets([]string{"lang", "none"}, zenith.Facets{"lang": {{Value: "en", Count: 3}, {Value: true, Count: 2}, {Value: 2.5, Count: 1}}})
	})
	for _, want := range []string{"rerank skipped", "car→auto (synonym)", "refnd→refund (edit 1)", "window", "1.500", "0.250", "terms: none", "lang", "en", "true", "2.5", "(no values)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if formatAttrValue(7) != "7" {
		t.Error("other kinds use their default form")
	}
}

func TestLogShowsFilteredTail(t *testing.T) {
	saved := logFlags
	defer func() { logFlags = saved }()
	logFlags.follow, logFlags.filter, logFlags.n = false, "ADD", 2
	path := filepath.Join(t.TempDir(), "activity.log")
	if out := stdout(t, func() {
		if err := runLog(path); err != nil {
			t.Error(err)
		}
	}); !strings.Contains(out, "No activity log") {
		t.Errorf("missing log: %q", out)
	}
	if err := os.WriteFile(path, []byte("ADD one\nDELETE x\nADD two\nADD three\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := stdout(t, func() {
		if err := runLog(path); err != nil {
			t.Error(err)
		}
	})
	if out != "ADD two\nADD three\n" {
		t.Errorf("out = %q", out)
	}
	if runLog(t.TempDir()) == nil {
		t.Error("a directory is not a log")
	}
}
