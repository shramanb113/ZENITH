package labels

import (
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Issue is one row of GitHub's issue list, which holds pull requests too.
type Issue struct {
	Number             int
	Title, Body, URL   string
	State, StateReason string
	IsPR, Merged       bool
}

// Commit is one commit of the default branch's first-parent line.
type Commit struct {
	Hash    string
	Parents []string
	Message string
}

// Link is an issue and the commits that say they fixed it, oldest first.
type Link struct {
	Issue   int
	Commits []Commit
	// Changelog and Text say where the link was found: a changelog file, or a
	// "fixes #N" in a pull request body or merge commit message.
	Changelog, Text bool
}

// DecodeIssues reads one page of the issue list.
func DecodeIssues(r io.Reader) ([]Issue, error) {
	var rows []struct {
		Number      int    `json:"number"`
		Title       string `json:"title"`
		Body        string `json:"body"`
		URL         string `json:"html_url"`
		State       string `json:"state"`
		StateReason string `json:"state_reason"`
		PullRequest *struct {
			MergedAt string `json:"merged_at"`
		} `json:"pull_request"`
	}
	if err := json.NewDecoder(r).Decode(&rows); err != nil {
		return nil, err
	}
	out := make([]Issue, len(rows))
	for i, x := range rows {
		out[i] = Issue{Number: x.Number, Title: x.Title, Body: x.Body, URL: x.URL, State: x.State, StateReason: x.StateReason}
		if x.PullRequest != nil {
			out[i].IsPR, out[i].Merged = true, x.PullRequest.MergedAt != ""
		}
	}
	return out, nil
}

var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// Visible drops HTML comments, which hold issue and pull request templates:
// their examples would read as links, and their instructions as the query.
func Visible(md string) string { return htmlComment.ReplaceAllString(md, "") }

// ClosedIssues is FixedIssues on the visible text, with repo's own long forms
// (its issue URL, owner/name#N) read as #N.
func ClosedIssues(msg, repo string) []int {
	long := regexp.MustCompile(`(?i)(?:https://github\.com/` + regexp.QuoteMeta(repo) + `/issues/|\b` + regexp.QuoteMeta(repo) + `#)(\d+)`)
	return FixedIssues(long.ReplaceAllString(Visible(msg), "#$1"))
}

// ChangelogPulls returns the pull requests named by the URL lines that end a
// changelog entry.
func ChangelogPulls(entry, repo string) []int {
	lines := strings.Split(strings.TrimSpace(entry), "\n")
	prefix := "https://github.com/" + repo + "/pull/"
	var out []int
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "https://") {
			break
		}
		if rest, ok := strings.CutPrefix(l, prefix); ok {
			if n, err := strconv.Atoi(strings.TrimSuffix(rest, "/")); err == nil {
				out = append(out, n)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

var (
	mergeSubject  = regexp.MustCompile(`^Merge pull request #(\d+) from `)
	squashSubject = regexp.MustCompile(`\(#(\d+)\)$`)
)

// MergedPull returns the pull request a commit's subject says it merged.
func MergedPull(msg string) (int, bool) {
	subject, _, _ := strings.Cut(msg, "\n")
	subject = strings.TrimSpace(subject)
	m := mergeSubject.FindStringSubmatch(subject)
	if m == nil {
		m = squashSubject.FindStringSubmatch(subject)
	}
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

// Links joins issues closed as completed to the first-parent commits (newest
// first) of the merged pull requests that fixed them. changelog maps an issue
// to the pull requests its changelog entry names. The result is in issue order.
func Links(issues map[int]Issue, commits []Commit, changelog map[int][]int, repo string) []Link {
	type found struct {
		at              []int // indexes into commits
		changelog, text bool
	}
	links := map[int]*found{}
	add := func(issue, at int, fromChangelog bool) {
		i, ok := issues[issue]
		if !ok || i.IsPR || i.State != "closed" || (i.StateReason != "" && i.StateReason != "completed") {
			return
		}
		f := links[issue]
		if f == nil {
			f = &found{}
			links[issue] = f
		}
		if !slices.Contains(f.at, at) {
			f.at = append(f.at, at)
		}
		if fromChangelog {
			f.changelog = true
		} else {
			f.text = true
		}
	}
	pulls := map[int]int{} // pull request -> index of its commit
	for at, c := range commits {
		n, ok := MergedPull(c.Message)
		if p := issues[n]; !ok || !p.IsPR || !p.Merged {
			continue
		}
		pulls[n] = at
		for _, text := range []string{issues[n].Body, c.Message} {
			for _, issue := range ClosedIssues(text, repo) {
				add(issue, at, false)
			}
		}
	}
	for issue, prs := range changelog {
		for _, p := range prs {
			if at, ok := pulls[p]; ok {
				add(issue, at, true)
			}
		}
	}
	out := make([]Link, 0, len(links))
	for issue, f := range links {
		slices.Sort(f.at)
		slices.Reverse(f.at)
		l := Link{Issue: issue, Changelog: f.changelog, Text: f.text}
		for _, at := range f.at {
			l.Commits = append(l.Commits, commits[at])
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b Link) int { return a.Issue - b.Issue })
	return out
}

// History is what labelling needs to know about the repository.
type History struct {
	Snapshots  []string // oldest first
	IsAncestor func(a, b string) bool
	Has        func(snapshot, path string) bool
	Changed    func(Commit) ([]string, error) // against the first parent
	// Answers picks the files that count among a change's paths; nil means Answers.
	Answers func(changed []string) []string
}

// Labelled is a link with the snapshot it is asked against and its answers.
type Labelled struct {
	Link
	Snapshot string
	Files    []string
}

// Label keeps the links with a snapshot older than their first fix and 1 to
// maxFiles answer files in it. The answers are those of every fix, and the
// oldest fix picks the snapshot, so no snapshot holds any of them.
func Label(links []Link, h History, maxFiles int) ([]Labelled, error) {
	answers := h.Answers
	if answers == nil {
		answers = Answers
	}
	var out []Labelled
	for _, l := range links {
		if len(l.Commits) == 0 || len(l.Commits[0].Parents) == 0 {
			continue
		}
		snap, ok := Assign(l.Commits[0].Parents[0], h.Snapshots, h.IsAncestor)
		if !ok {
			continue
		}
		var files []string
		for _, c := range l.Commits {
			changed, err := h.Changed(c)
			if err != nil {
				return nil, err
			}
			for _, p := range answers(changed) {
				if h.Has(snap, p) {
					files = append(files, p)
				}
			}
		}
		slices.Sort(files)
		files = slices.Compact(files)
		if len(files) >= 1 && len(files) <= maxFiles {
			out = append(out, Labelled{Link: l, Snapshot: snap, Files: files})
		}
	}
	return out, nil
}
