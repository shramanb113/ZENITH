package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

const (
	armGrep    = "grep"
	armKeyword = "keyword"
	armZenith  = "zenith"

	// Every tool result is cut here, about 2,000 tokens: the default budget of
	// zenith-mcp's retrieve and read_document.
	maxResultChars = 8000
)

var armNames = []string{armGrep, armKeyword, armZenith}

func validArm(a string) bool { return slices.Contains(armNames, a) }

// env is what the tools look things up in.
type env struct {
	root  string
	files []string // slash-separated, relative to root
	dbs   map[string]*zenith.DB
}

// newEnv indexes the corpus for the arms that need it.
func newEnv(ctx context.Context, work, root string, files, arms []string, embedder string, log io.Writer) (*env, func(), error) {
	e := &env{root: root, files: files, dbs: map[string]*zenith.DB{}}
	closeAll := func() {
		for _, db := range e.dbs {
			_ = db.Close()
		}
	}
	for _, arm := range arms {
		if arm == armGrep {
			continue
		}
		// The options zenith-mcp opens a collection with.
		opts := []zenith.Option{zenith.WithoutWordVectors()}
		switch {
		case arm == armKeyword:
			opts = append(opts, zenith.WithBM25Only())
		case embedder == "bundled":
			opts = append(opts, zenith.WithRequireSemantic())
		case embedder == "ollama" || strings.HasPrefix(embedder, "ollama:"):
			opts = append(opts, zenith.WithOllama("", strings.TrimPrefix(strings.TrimPrefix(embedder, "ollama"), ":")))
		default:
			closeAll()
			return nil, nil, fmt.Errorf("unknown -embedder %q", embedder)
		}
		start := time.Now()
		name := arm
		if arm == armZenith {
			name += "-" + strings.ReplaceAll(embedder, ":", "-")
		}
		db, err := zenith.Open(filepath.Join(work, name+".db"), opts...)
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("open %s index: %w", arm, err)
		}
		e.dbs[arm] = db
		rep, err := db.AddDir(ctx, root)
		if err != nil {
			closeAll()
			return nil, nil, fmt.Errorf("index for %s: %w", arm, err)
		}
		if len(rep.Failed) > 0 {
			fmt.Fprintf(log, "%s: %d files failed: %v\n", arm, len(rep.Failed), rep.Failed)
		}
		fmt.Fprintf(log, "%s: %d files indexed, %d already there, in %.0fs\n", arm, rep.Added+rep.Updated, rep.Unchanged, time.Since(start).Seconds())
	}
	return e, closeAll, nil
}

func tool(name, description string, required []string, props map[string]any) anthropic.ToolUnionParam {
	return anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
		Name:        name,
		Description: anthropic.String(description),
		InputSchema: anthropic.ToolInputSchemaParam{Properties: props, Required: required},
	}}
}

func str(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
func num(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }

var readTool = tool("read_file", "Read part of a file by line numbers.", []string{"path"}, map[string]any{
	"path":       str("File path relative to the repository root."),
	"start_line": num("First line, from 1 (default 1)."),
	"end_line":   num("Last line (default: the end)."),
})

// toolsFor is what a model in arm may call. The two ZENITH arms offer the same
// tools; only the index behind them differs.
func toolsFor(arm string) []anthropic.ToolUnionParam {
	if arm == armGrep {
		return []anthropic.ToolUnionParam{
			tool("grep", "Search file contents for a regular expression (Go syntax; prefix (?i) to ignore case). Returns path:line: text.",
				[]string{"pattern"}, map[string]any{
					"pattern": str("Regular expression."),
					"path":    str("Only search files whose path starts with this, or whose name matches this glob such as *.go."),
				}),
			tool("list_files", "List the files of the repository.", []string{}, map[string]any{
				"path": str("Only files whose path starts with this, or whose name matches this glob."),
			}),
			readTool,
		}
	}
	return []anthropic.ToolUnionParam{
		tool("retrieve", "Search the repository and get the best passages, numbered, with a source file and line range for each.",
			[]string{"query"}, map[string]any{"query": str("Question or search query.")}),
		readTool,
	}
}

// call runs one tool. A returned error is shown to the model.
func (e *env) call(ctx context.Context, arm, name string, input []byte) (string, error) {
	var in struct {
		Pattern   string `json:"pattern"`
		Path      string `json:"path"`
		Query     string `json:"query"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %v", err)
	}
	switch {
	case name == "read_file":
		return e.read(in.Path, in.StartLine, in.EndLine)
	case arm == armGrep && name == "grep":
		return e.grep(in.Pattern, in.Path)
	case arm == armGrep && name == "list_files":
		return cut(strings.Join(e.matching(in.Path), "\n")), nil
	case arm != armGrep && name == "retrieve":
		return e.retrieve(ctx, arm, in.Query)
	}
	return "", fmt.Errorf("no tool %q", name)
}

func (e *env) matching(filter string) []string {
	filter = strings.TrimPrefix(filepath.ToSlash(filter), "./")
	if filter == "" || filter == "." {
		return e.files
	}
	var out []string
	for _, f := range e.files {
		if ok, _ := path.Match(filter, path.Base(f)); ok || strings.HasPrefix(f, filter) {
			out = append(out, f)
		}
	}
	return out
}

func (e *env) grep(pattern, filter string) (string, error) {
	if pattern == "" {
		return "", errors.New("pattern is required")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, f := range e.matching(filter) {
		data, err := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(f)))
		if err != nil {
			return "", err
		}
		for i, line := range strings.Split(string(data), "\n") {
			if !re.MatchString(line) {
				continue
			}
			if len(line) > 200 {
				line = strings.ToValidUTF8(line[:200], "") + "..."
			}
			fmt.Fprintf(&b, "%s:%d: %s\n", f, i+1, strings.TrimRight(line, "\r"))
			if b.Len() > maxResultChars {
				return cut(b.String()), nil
			}
		}
	}
	if b.Len() == 0 {
		return "No matches.", nil
	}
	return b.String(), nil
}

func (e *env) read(name string, start, end int) (string, error) {
	name = strings.TrimPrefix(filepath.ToSlash(name), "./")
	if !slices.Contains(e.files, name) {
		return "", fmt.Errorf("no file %q", name)
	}
	data, err := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(name)))
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	first, last := max(start, 1), len(lines)
	if end > 0 {
		last = min(end, last)
	}
	var b strings.Builder
	for n := first; n <= last; n++ {
		line := fmt.Sprintf("%d\t%s\n", n, strings.TrimRight(lines[n-1], "\r"))
		if b.Len()+len(line) > maxResultChars {
			fmt.Fprintf(&b, "(cut: continue at line %d of %d)\n", n, len(lines))
			break
		}
		b.WriteString(line)
	}
	return b.String(), nil
}

func (e *env) retrieve(ctx context.Context, arm, query string) (string, error) {
	if strings.TrimSpace(query) == "" {
		return "", errors.New("query is required")
	}
	pc, err := e.dbs[arm].Retrieve(ctx, query, zenith.RetrieveOptions{})
	if err != nil {
		return "", err
	}
	if len(pc.Citations) == 0 {
		return "No matching passages.", nil
	}
	var b strings.Builder
	b.WriteString(pc.Text)
	b.WriteString("\n\nSources:\n")
	for _, c := range pc.Citations {
		src := zenith.Location(c.Attrs)
		if src == "" {
			src = c.Source
		}
		// Indexed names are absolute; the model knows the repository by relative ones.
		src = filepath.ToSlash(strings.TrimPrefix(src, e.root+string(filepath.Separator)))
		fmt.Fprintf(&b, "[%d] %s\n", c.N, src)
	}
	return b.String(), nil
}

func cut(s string) string {
	if len(s) <= maxResultChars {
		return s
	}
	return strings.ToValidUTF8(s[:maxResultChars], "") + "\n(cut: narrow the search)"
}
