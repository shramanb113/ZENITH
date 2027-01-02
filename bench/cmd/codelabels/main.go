// Command codelabels turns a repository's history and its downloaded issue list
// into a code-search collection for cmd/retrieval -code. It only reads the
// repository; nothing in it is built or run. The labels in labels/restic came
// from the 2026-12 download with:
//
//	go run ./cmd/codelabels -repo <clone> -api <dir of issues-*.json> -name restic/restic
//	    -tags v0.7.2,v0.9.0,v0.9.5,v0.10.0,v0.12.0,v0.14.0,v0.15.0,v0.17.0
//	    -out <corpus dir> -labels labels/restic
//
// (one command line).
package main

import (
	"archive/tar"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/shramanb113/ZENITH/bench/internal/labels"
)

const maxAnswers = 10

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "codelabels:", err)
		os.Exit(1)
	}
}

// repository is what the command asks of git.
type repository interface {
	FirstParent() ([]labels.Commit, error)     // HEAD's first-parent line, newest first
	Changed(c labels.Commit) ([]string, error) // against the first parent
	// Since returns rev's commit, and it with every commit of HEAD's history
	// that descends from it.
	Since(rev string) (string, map[string]bool, error)
	Files(rev string) (map[string]bool, error) // paths in rev's tree
	Export(rev string, to func(*tar.Reader) error) error
}

func run() error {
	repo := flag.String("repo", "", "clone of the repository")
	api := flag.String("api", "", "directory of issues-*.json pages (issues and pull requests)")
	name := flag.String("name", "restic/restic", "owner/name on GitHub")
	tags := flag.String("tags", "", "comma-separated release tags, oldest first; the newest 2 are the test split")
	out := flag.String("out", "", "collection directory to write")
	labelsDir := flag.String("labels", "", "also write ids and paths, without issue text, here")
	lang := flag.String("lang", "go", "language of the files that count as answers: go or python")
	seed := flag.Uint64("seed", 1, "seed of the check.csv sample")
	sample := flag.Int("sample", 50, "queries in check.csv")
	flag.Parse()
	if *lang != "go" && *lang != "python" {
		return fmt.Errorf("-lang must be go or python, not %q", *lang)
	}
	snaps := strings.Split(*tags, ",")
	if *repo == "" || *api == "" || *out == "" || len(snaps) < 3 {
		return fmt.Errorf("-repo, -api, -out and at least 3 -tags are required")
	}

	var git repository = gitRepo(*repo)
	issues, err := readIssues(*api)
	if err != nil {
		return err
	}
	commits, err := git.FirstParent()
	if err != nil {
		return err
	}
	changelog, err := readChangelog(filepath.Join(*repo, "changelog"), *name)
	if err != nil {
		return err
	}
	links := labels.Links(issues, commits, changelog, *name)

	commit := map[string]string{}         // snapshot -> its commit
	since := map[string]map[string]bool{} // snapshot -> it and its descendants
	files := map[string]map[string]bool{}
	for i, s := range snaps {
		if commit[s], since[s], err = git.Since(s); err != nil {
			return err
		}
		if i > 0 && !since[snaps[i-1]][commit[s]] {
			return fmt.Errorf("-tags must be oldest first: %s does not descend from %s", s, snaps[i-1])
		}
		if files[s], err = git.Files(s); err != nil {
			return err
		}
	}
	answers := labels.Answers
	if *lang == "python" {
		answers = labels.PythonAnswers
	}
	queries, err := labels.Label(links, labels.History{
		Answers:    answers,
		Snapshots:  snaps,
		IsAncestor: func(snap, commit string) bool { return since[snap][commit] },
		Has:        func(snap, path string) bool { return files[snap][path] },
		Changed:    git.Changed,
	}, maxAnswers)
	if err != nil {
		return err
	}

	if err := os.RemoveAll(filepath.Join(*out, "snapshots")); err != nil {
		return err
	}
	for _, s := range snaps {
		dir := filepath.Join(*out, "snapshots", s)
		if err := git.Export(s, func(r *tar.Reader) error { return extract(r, dir) }); err != nil {
			return fmt.Errorf("export %s: %w", s, err)
		}
	}
	if err := write(*out, *labelsDir, snaps, issues, queries); err != nil {
		return err
	}
	if err := writeCheck(filepath.Join(*out, "check.csv"), issues, queries, *seed, *sample); err != nil {
		return err
	}
	report(snaps, links, queries)
	return nil
}

func split(snaps []string, snapshot string) string {
	if slices.Index(snaps, snapshot) >= len(snaps)-2 {
		return "test"
	}
	return "dev"
}

func queryID(issue int) string { return "issue-" + strconv.Itoa(issue) }

// write makes queries.jsonl and qrels/ under out, and the same labels without
// issue text under labelsDir.
func write(out, labelsDir string, snaps []string, issues map[int]labels.Issue, queries []labels.Labelled) error {
	var jsonl, index bytes.Buffer
	qrels := map[string]*bytes.Buffer{}
	for _, s := range []string{"dev", "test"} {
		qrels[s] = bytes.NewBufferString("query-id\tcorpus-id\tscore\n")
	}
	enc := json.NewEncoder(&jsonl)
	enc.SetEscapeHTML(false)
	index.WriteString("query-id\tsnapshot\n")
	for _, q := range queries {
		id, i := queryID(q.Issue), issues[q.Issue]
		err := enc.Encode(struct {
			ID       string `json:"_id"`
			Text     string `json:"text"`
			Snapshot string `json:"snapshot"`
		}{id, labels.Query(i.Title, strings.TrimSpace(labels.Visible(i.Body))), q.Snapshot})
		if err != nil {
			return err
		}
		fmt.Fprintf(&index, "%s\t%s\n", id, q.Snapshot)
		for _, f := range q.Files {
			fmt.Fprintf(qrels[split(snaps, q.Snapshot)], "%s\t%s\t1\n", id, f)
		}
	}
	all := map[string][]byte{
		filepath.Join(out, "queries.jsonl"):     jsonl.Bytes(),
		filepath.Join(out, "qrels", "dev.tsv"):  qrels["dev"].Bytes(),
		filepath.Join(out, "qrels", "test.tsv"): qrels["test"].Bytes(),
	}
	if labelsDir != "" {
		all[filepath.Join(labelsDir, "snapshots.tsv")] = index.Bytes()
		all[filepath.Join(labelsDir, "qrels", "dev.tsv")] = qrels["dev"].Bytes()
		all[filepath.Join(labelsDir, "qrels", "test.tsv")] = qrels["test"].Bytes()
	}
	for path, data := range all {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// writeCheck samples queries for a person to judge.
func writeCheck(path string, issues map[int]labels.Issue, queries []labels.Labelled, seed uint64, n int) error {
	picked := rand.New(rand.NewPCG(seed, 0)).Perm(len(queries))[:min(n, len(queries))]
	slices.Sort(picked)
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	rows := [][]string{{"issue", "title", "url", "files", "verdict"}}
	for _, k := range picked {
		q := queries[k]
		i := issues[q.Issue]
		title := i.Title
		// A spreadsheet would run a title that starts like a formula.
		if title != "" && strings.ContainsRune("=+-@\t\r", rune(title[0])) {
			title = "'" + title
		}
		rows = append(rows, []string{strconv.Itoa(q.Issue), title, i.URL, strings.Join(q.Files, " "), ""})
	}
	if err := w.WriteAll(rows); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

func report(snaps []string, links []labels.Link, queries []labels.Labelled) {
	perSnap, source, perSplit := map[string]int{}, map[string]int{}, map[string]int{}
	for _, q := range queries {
		perSnap[q.Snapshot]++
		perSplit[split(snaps, q.Snapshot)]++
		switch {
		case q.Changelog && q.Text:
			source["both"]++
		case q.Changelog:
			source["changelog only"]++
		default:
			source["pull request body or merge message only"]++
		}
	}
	fmt.Printf("linked issues %d, queries %d: dev %d, test %d\n", len(links), len(queries), perSplit["dev"], perSplit["test"])
	for _, s := range snaps {
		fmt.Printf("  %-8s %-4s %d\n", s, split(snaps, s), perSnap[s])
	}
	for _, k := range []string{"changelog only", "pull request body or merge message only", "both"} {
		fmt.Printf("  link from %s: %d\n", k, source[k])
	}
}

func readIssues(dir string) (map[int]labels.Issue, error) {
	pages, err := filepath.Glob(filepath.Join(dir, "issues-*.json"))
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("no issues-*.json under %s", dir)
	}
	out := map[int]labels.Issue{}
	for _, p := range pages {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		rows, err := labels.DecodeIssues(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		for _, i := range rows {
			out[i.Number] = i
		}
	}
	return out, nil
}

// readChangelog maps each issue-N file under dir to the pull requests it names.
func readChangelog(dir, repo string) (map[int][]int, error) {
	out := map[int][]int{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil && p == dir && errors.Is(err, fs.ErrNotExist) {
			return nil // not every project keeps one
		}
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		num, ok := strings.CutPrefix(d.Name(), "issue-")
		n, numErr := strconv.Atoi(num)
		if !ok || numErr != nil {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[n] = append(out[n], labels.ChangelogPulls(string(b), repo)...)
		return nil
	})
	return out, err
}

// extract writes the regular files of a tar stream under dir.
func extract(r *tar.Reader, dir string) error {
	for {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := filepath.FromSlash(h.Name)
		if !filepath.IsLocal(name) || slices.Contains(strings.Split(h.Name, "/"), ".git") {
			return fmt.Errorf("unsafe path in archive: %q", h.Name)
		}
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
}

// gitRepo runs git on the clone in this directory.
type gitRepo string

func (g gitRepo) command(args ...string) *exec.Cmd {
	// Files and names must come out as committed, whatever this machine's git
	// is set to do.
	fixed := []string{"-C", string(g), "-c", "core.autocrlf=false", "-c", "core.eol=lf", "-c", "core.fsmonitor=false"}
	return exec.Command("git", append(fixed, args...)...)
}

func (g gitRepo) run(args ...string) (string, error) {
	var stderr bytes.Buffer
	cmd := g.command(args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, stderr.String())
	}
	return string(out), nil
}

// fields splits NUL-terminated output.
func fields(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}

func (g gitRepo) FirstParent() ([]labels.Commit, error) {
	out, err := g.run("log", "-z", "--first-parent", "--format=%H%x00%P%x00%B", "HEAD")
	if err != nil {
		return nil, err
	}
	f := fields(out)
	if len(f)%3 != 0 {
		return nil, fmt.Errorf("git log: %d fields is not a multiple of 3", len(f))
	}
	commits := make([]labels.Commit, 0, len(f)/3)
	for i := 0; i < len(f); i += 3 {
		commits = append(commits, labels.Commit{Hash: f[i], Parents: strings.Fields(f[i+1]), Message: f[i+2]})
	}
	return commits, nil
}

// Changed lists a renamed file under both names, so the name the snapshot knows
// is not lost.
func (g gitRepo) Changed(c labels.Commit) ([]string, error) {
	out, err := g.run("diff", "--name-only", "--no-renames", "--no-ext-diff", "--no-textconv", "-z", c.Parents[0], c.Hash, "--")
	return fields(out), err
}

func (g gitRepo) Since(rev string) (string, map[string]bool, error) {
	out, err := g.run("rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", nil, err
	}
	hash := strings.TrimSpace(out)
	// A release on a side branch would silently match no fix.
	if _, err := g.run("merge-base", "--is-ancestor", hash, "HEAD"); err != nil {
		return "", nil, fmt.Errorf("%s is not in HEAD's history: %w", rev, err)
	}
	out, err = g.run("rev-list", "--ancestry-path", hash+"..HEAD", "--")
	if err != nil {
		return "", nil, err
	}
	m := set(strings.Fields(out))
	m[hash] = true
	return hash, m, nil
}

func (g gitRepo) Files(rev string) (map[string]bool, error) {
	out, err := g.run("ls-tree", "-r", "-z", "--name-only", "--end-of-options", rev)
	return set(fields(out)), err
}

func (g gitRepo) Export(rev string, to func(*tar.Reader) error) error {
	var stderr bytes.Buffer
	cmd := g.command("archive", "--format=tar", "--end-of-options", rev)
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	err = to(tar.NewReader(pipe))
	if err == nil {
		_, err = io.Copy(io.Discard, pipe) // the tar's trailing padding
	} else {
		cmd.Process.Kill()
	}
	if werr := cmd.Wait(); err == nil && werr != nil {
		err = fmt.Errorf("git archive: %w: %s", werr, stderr.String())
	}
	return err
}

func set(keys []string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}
