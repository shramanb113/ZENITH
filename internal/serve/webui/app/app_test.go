package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/metruzanca/gothic"
)

func step(t *testing.T, m Model, msg gothic.Msg) (Model, gothic.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

// calls runs cmd far enough to see which procedure it calls: on the server the
// generated stubs panic with their name.
func calls(t *testing.T, cmd gothic.Cmd, name string) {
	t.Helper()
	if cmd == nil {
		t.Fatalf("no command calls %s", name)
	}
	defer func() {
		if got := fmt.Sprint(recover()); !strings.Contains(got, name+" is a client-only") {
			t.Errorf("command called %q, want %s", got, name)
		}
	}()
	cmd()
}

func TestSearching(t *testing.T) {
	m := Model{Overview: Overview{Collection: "c"}}
	if m.Init() != nil {
		t.Error("Init has a command")
	}
	if _, cmd := step(t, m, SearchClicked{}); cmd != nil {
		t.Error("an empty question is searched")
	}
	if _, cmd := step(t, Model{Query: "q"}, SearchClicked{}); cmd != nil {
		t.Error("searched without a collection")
	}
	m, _ = step(t, m, QueryChanged{Text: "refunds"})
	m.Error = "old"
	m, cmd := step(t, m, SearchClicked{})
	if !m.Searching || m.Asked != 1 || m.Error != "" {
		t.Errorf("%+v", m)
	}
	calls(t, cmd, "Search")

	// An answer to an earlier question is dropped.
	late, _ := step(t, m, Searched{Asked: 0, Result: SearchResult{Query: "old"}})
	late, _ = step(t, late, SearchFailed{Asked: 0, Message: "old"})
	if !late.Searching || late.Answered || late.Error != "" {
		t.Errorf("a stale answer was taken: %+v", late)
	}
	done, _ := step(t, m, Searched{Asked: 1, Result: SearchResult{Query: "refunds"}})
	if done.Searching || !done.Answered || done.Result.Query != "refunds" {
		t.Errorf("%+v", done)
	}
	failed, _ := step(t, m, SearchFailed{Asked: 1, Message: "broken"})
	if failed.Searching || failed.Answered || failed.Error != "broken" {
		t.Errorf("%+v", failed)
	}
}

func TestPickingACollection(t *testing.T) {
	m := Model{Overview: Overview{Collection: "a"}, Answered: true, Searching: true, Error: "x", AddMessage: "Indexed", AddError: "no"}
	m, cmd := step(t, m, CollectionPicked{Name: "b"})
	if m.Overview.Collection != "b" || m.Answered || m.Searching || m.Error != "" || m.Asked != 1 || m.AddMessage+m.AddError != "" {
		t.Errorf("%+v", m)
	}
	calls(t, cmd, "Describe")
	same, _ := step(t, m, OverviewLoaded{Overview: Overview{Collection: "b", Indexed: "2 files indexed"}})
	if same.Overview.Indexed != "2 files indexed" {
		t.Errorf("%+v", same)
	}
	other, _ := step(t, m, OverviewLoaded{Overview: Overview{Collection: "a", Indexed: "9 files indexed"}})
	if other.Overview.Collection != "b" || other.Overview.Indexed != "" {
		t.Errorf("a late overview was taken: %+v", other)
	}
}

func TestAddingAFolder(t *testing.T) {
	if _, cmd := step(t, Model{}, AddClicked{}); cmd != nil {
		t.Error("added an empty path")
	}
	if _, cmd := step(t, Model{Folder: "/x", Adding: true}, AddClicked{}); cmd != nil {
		t.Error("added twice")
	}
	m, _ := step(t, Model{AddError: "old", AddMessage: "old"}, FolderChanged{Text: "/notes"})
	m, _ = step(t, m, NameChanged{Text: "notes"})
	m, cmd := step(t, m, AddClicked{})
	if !m.Adding || m.AddError != "" || m.AddMessage != "" {
		t.Errorf("%+v", m)
	}
	calls(t, cmd, "AddFolder")
	failed, _ := step(t, m, AddFailed{Message: "no such folder"})
	if failed.Adding || failed.AddError != "no such folder" || failed.Folder != "/notes" {
		t.Errorf("%+v", failed)
	}
	m.Answered, m.Error = true, "x"
	done, _ := step(t, m, Added{Result: AddResult{Message: "Indexed", Overview: Overview{Collection: "notes"}}})
	if done.Adding || done.Folder != "" || done.NewName != "" || done.Answered || done.Error != "" ||
		done.AddMessage != "Indexed" || done.Overview.Collection != "notes" {
		t.Errorf("%+v", done)
	}
}

// Every state of the screen renders, and says which state it is.
func TestViewStates(t *testing.T) {
	full := Overview{Collections: []string{"a", "b"}, Collection: "b", Indexed: "3 files indexed"}
	answer := SearchResult{
		Passages: []Passage{{Key: "k", N: 1, Source: "n/a.go", Path: "/n/a.go", Location: "lines 1–2", Percent: 80,
			Score: "0.80", Code: true, Segments: []Segment{{Text: "<b>", Hit: true}}}},
		AnswerTokens: "12", FullTokens: "1,234", Files: "1 cited file", Elapsed: "3 ms",
	}
	small := answer
	small.Small = true
	weak := answer
	weak.Weak = true
	for name, c := range map[string]struct {
		m    Model
		want []string
	}{
		"empty":   {Model{Overview: Overview{Empty: true}}, []string{"Nothing is indexed here yet"}},
		"ready":   {Model{Overview: full}, []string{"Ask your files a question", `selected data-gothic-key="b"`}},
		"loading": {Model{Overview: full, Searching: true}, []string{"Searching…"}},
		"error":   {Model{Overview: full, Error: "it broke"}, []string{"That did not work", "it broke"}},
		"nothing": {Model{Overview: full, Answered: true}, []string{"Nothing relevant found", "Ask a question to see"}},
		"answer": {Model{Overview: full, Answered: true, Result: answer}, []string{"n/a.go", "lines 1–2", "&lt;b&gt;",
			"text code", "This answer", "Reading the cited files in full", "1,234", "3 ms"}},
		"small":   {Model{Overview: full, Answered: true, Result: small}, []string{"small enough to read whole"}},
		"weak":    {Model{Overview: full, Answered: true, Result: weak}, []string{"Low relevance on every source", "n/a.go"}},
		"keyword": {Model{Overview: full, Keyword: true}, []string{"Keyword search only"}},
		"adding":  {Model{Overview: full, Adding: true}, []string{"Indexing the folder…"}},
		"added":   {Model{Overview: full, AddMessage: "Indexed 3 files"}, []string{"Indexed 3 files"}},
		"refused": {Model{Overview: full, AddError: "no folder"}, []string{"no folder"}},
	} {
		var page strings.Builder
		model := c.m
		a := gothic.NewAppFunc(func(*http.Request) Model { return model })
		if err := a.Render(io.Writer(&page), httptest.NewRequest("GET", "/", nil)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, want := range c.want {
			if !strings.Contains(page.String(), want) {
				t.Errorf("%s: page lacks %q:\n%s", name, want, page.String())
			}
		}
	}
}
