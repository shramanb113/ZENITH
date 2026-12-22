package labels

import (
	"reflect"
	"strings"
	"testing"
)

func TestVisible(t *testing.T) {
	got := Visible("<!--\r\nCloses #1234\r\n-->\r\nbody <!-- a --> text <!-- open")
	if want := "\r\nbody  text <!-- open"; got != want {
		t.Fatalf("Visible = %q, want %q", got, want)
	}
}

func TestClosedIssues(t *testing.T) {
	got := ClosedIssues("<!-- use \"Closes #1\" -->\nCloses https://github.com/o/r/issues/2, fixes o/r#3\nfixes https://github.com/x/y/issues/4 and fixes #5", "o/r")
	if want := []int{2, 3, 5}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ClosedIssues = %v, want %v", got, want)
	}
}

func TestChangelogPulls(t *testing.T) {
	got := ChangelogPulls("Bugfix: x\n\nsee https://github.com/o/r/pull/9 inline\n\nhttps://github.com/o/r/issues/1\r\nhttps://github.com/o/r/pull/2\r\nhttps://github.com/x/y/pull/3\nhttps://github.com/o/r/pull/4\n", "o/r")
	if want := []int{2, 4}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ChangelogPulls = %v, want %v", got, want)
	}
}

func TestMergedPull(t *testing.T) {
	for msg, want := range map[string]int{
		"Merge pull request #12 from a/b\n\nx": 12,
		"cmd: fix it (#13)\n\nbody":            13,
		"cmd: see (#14) later":                 0,
		"plain\n\nMerge pull request #15":      0,
	} {
		got, ok := MergedPull(msg)
		if got != want || ok != (want != 0) {
			t.Errorf("MergedPull(%q) = %d, %v; want %d", msg, got, ok, want)
		}
	}
}

func TestDecodeIssues(t *testing.T) {
	got, err := DecodeIssues(strings.NewReader(`[{"number":1,"title":"t","body":null,"html_url":"u","state":"closed","state_reason":"completed"},
		{"number":2,"state":"closed","pull_request":{"merged_at":"2020-01-01T00:00:00Z"}},
		{"number":3,"state":"closed","pull_request":{"merged_at":null}}]`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Issue{
		{Number: 1, Title: "t", URL: "u", State: "closed", StateReason: "completed"},
		{Number: 2, State: "closed", IsPR: true, Merged: true},
		{Number: 3, State: "closed", IsPR: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DecodeIssues = %+v", got)
	}
}

func closed(n int) Issue { return Issue{Number: n, State: "closed", StateReason: "completed"} }
func pr(n int, body string) Issue {
	return Issue{Number: n, State: "closed", IsPR: true, Merged: true, Body: body}
}

func TestLinks(t *testing.T) {
	issues := map[int]Issue{
		1: closed(1), 2: closed(2), 3: {Number: 3, State: "closed", StateReason: "not_planned"},
		4: closed(4), 5: {Number: 5, State: "open"},
		10: pr(10, "Closes #1\nCloses #3\nfixes #11\nfixes #5"), 11: pr(11, ""), 12: {Number: 12, IsPR: true},
	}
	commits := []Commit{ // newest first
		{Hash: "c", Message: "Merge pull request #11 from a/b\n\nfixes #2"},
		{Hash: "b", Message: "squash (#10)"},
		{Hash: "a", Message: "closed unmerged (#12)\n\nfixes #4"},
	}
	got := Links(issues, commits, map[int][]int{1: {11, 99}}, "o/r")
	want := []Link{
		{Issue: 1, Commits: []Commit{commits[1], commits[0]}, Changelog: true, Text: true},
		{Issue: 2, Commits: []Commit{commits[0]}, Text: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Links = %+v", got)
	}
}

func TestLabel(t *testing.T) {
	// r < s1 < p1 < s2 < p2; a fix's commit names its first parent.
	order := map[string]int{"r": 0, "s1": 1, "p1": 2, "s2": 3, "p2": 4}
	changed := map[string][]string{
		"f1": {"a.go", "new.go", "a_test.go"},
		"f2": {"b.go"},
		"f3": {"only_new.go"},
		"f4": {"a.go"},
	}
	files := map[string]map[string]bool{"s1": {"a.go": true, "b.go": true}, "s2": {"a.go": true, "b.go": true}}
	link := func(n int, hashes ...string) Link {
		l := Link{Issue: n}
		for _, h := range hashes {
			parent := map[string]string{"f1": "p1", "f2": "p2", "f3": "p2", "f4": "r"}[h]
			l.Commits = append(l.Commits, Commit{Hash: h, Parents: []string{parent}})
		}
		return l
	}
	got, err := Label(
		// Issue 1 was fixed twice: the earlier fix decides the snapshot.
		[]Link{link(1, "f1", "f2"), link(2, "f2"), link(3, "f3"), link(4, "f4")},
		History{
			Snapshots:  []string{"s1", "s2"},
			IsAncestor: func(a, b string) bool { return order[a] <= order[b] },
			Has:        func(snap, path string) bool { return files[snap][path] },
			Changed:    func(c Commit) ([]string, error) { return changed[c.Hash], nil },
		}, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []Labelled{{Link: link(2, "f2"), Snapshot: "s2", Files: []string{"b.go"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("max 1: %+v", got)
	}
	got, err = Label([]Link{link(1, "f1", "f2")}, History{
		Snapshots:  []string{"s1", "s2"},
		IsAncestor: func(a, b string) bool { return order[a] <= order[b] },
		Has:        func(snap, path string) bool { return files[snap][path] },
		Changed:    func(c Commit) ([]string, error) { return changed[c.Hash], nil },
	}, 10)
	if err != nil {
		t.Fatal(err)
	}
	want = []Labelled{{Link: link(1, "f1", "f2"), Snapshot: "s1", Files: []string{"a.go", "b.go"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("union: %+v", got)
	}
}
