package crawler

import (
	"github.com/shramanb113/ZENITH/internal/ingest/sharedfile"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Ignorer decides what a walk of one folder leaves out: what Skipped names, and
// what the .gitignore files in the folder and below it exclude. It reads each
// .gitignore once, and is not safe for concurrent use.
type Ignorer struct {
	root  string
	rules map[string][]ignoreRule // by folder
}

type ignoreRule struct {
	re      *regexp.Regexp // matched against the path below the rule's folder
	negate  bool
	dirOnly bool
}

// NewIgnorer returns the Ignorer of the folder root.
func NewIgnorer(root string) *Ignorer {
	return &Ignorer{root: filepath.Clean(root), rules: map[string][]ignoreRule{}}
}

// Skip reports whether the entry at p, below the root, is left out. It does not
// look at the folders above p: a walk does not enter a skipped one.
func (g *Ignorer) Skip(p string, isDir bool) bool {
	if Skipped(filepath.Base(p), isDir) {
		return true
	}
	var dirs []string // from p's folder up to the root
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if d == g.root || d == filepath.Dir(d) {
			break
		}
	}
	ignored := false // the last rule that matches wins, deeper files last
	for i := len(dirs) - 1; i >= 0; i-- {
		rel, err := filepath.Rel(dirs[i], p)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		for _, r := range g.load(dirs[i]) {
			if (isDir || !r.dirOnly) && r.re.MatchString(rel) {
				ignored = !r.negate
			}
		}
	}
	return ignored
}

// Excludes reports whether p, a file below the root, is left out because of its
// own name or that of a folder between it and the root.
func (g *Ignorer) Excludes(p string) bool {
	rel, err := filepath.Rel(g.root, p)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	at := g.root
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		at = filepath.Join(at, part)
		if g.Skip(at, i < len(parts)-1 || isDirectory(at)) {
			return true
		}
	}
	return false
}

func (g *Ignorer) load(dir string) []ignoreRule {
	if rules, ok := g.rules[dir]; ok {
		return rules
	}
	var rules []ignoreRule
	data, _ := sharedfile.ReadFile(filepath.Join(dir, ".gitignore"))
	for _, line := range strings.Split(string(data), "\n") {
		if r, ok := parseIgnoreLine(line); ok {
			rules = append(rules, r)
		}
	}
	g.rules[dir] = rules
	return rules
}

// trimTrailingBlanks drops what ends a line, but not a blank that a backslash
// escapes.
func trimTrailingBlanks(line string) string {
	trimmed := strings.TrimRight(line, " \r\t")
	escapes := len(trimmed) - len(strings.TrimRight(trimmed, `\`))
	if escapes%2 == 1 && len(trimmed) < len(line) {
		return line[:len(trimmed)+1]
	}
	return trimmed
}

func parseIgnoreLine(line string) (r ignoreRule, ok bool) {
	line = trimTrailingBlanks(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || strings.HasPrefix(line, "#") {
		return r, false
	}
	if rest, neg := strings.CutPrefix(line, "!"); neg {
		r.negate, line = true, rest
	}
	if rest, dir := strings.CutSuffix(line, "/"); dir {
		r.dirOnly, line = true, rest
	}
	// A pattern with a slash is relative to its folder; one without matches at
	// any depth.
	anchored := strings.Contains(line, "/")
	line = path.Clean("/" + line)[1:]
	if line == "" {
		return r, false
	}
	var re strings.Builder
	re.WriteString("^")
	if !anchored {
		re.WriteString("(?:.*/)?")
	}
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\':
			// The next byte stands for itself. One outside ASCII does anyway.
			if i+1 < len(line) && line[i+1] < 0x80 {
				re.WriteString(regexp.QuoteMeta(line[i+1 : i+2]))
				i++
			}
		case strings.HasPrefix(line[i:], "**/"):
			re.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(line[i:], "**"):
			re.WriteString(".*")
			i++
		case c == '*':
			re.WriteString("[^/]*")
		case c == '?':
			re.WriteString("[^/]")
		case c == '[':
			end := strings.IndexByte(line[i+1:], ']')
			if end < 1 {
				re.WriteString(`\[`)
				continue
			}
			class := line[i+1 : i+1+end]
			if rest, neg := strings.CutPrefix(class, "!"); neg {
				class = "^" + rest
			}
			re.WriteString("[" + strings.ReplaceAll(class, `\`, `\\`) + "]")
			i += end + 1
		default:
			if c < 0x80 {
				re.WriteString(regexp.QuoteMeta(line[i : i+1]))
			} else {
				re.WriteByte(c)
			}
		}
	}
	re.WriteString("$")
	compiled, err := regexp.Compile(re.String())
	if err != nil {
		return r, false
	}
	r.re = compiled
	return r, true
}
