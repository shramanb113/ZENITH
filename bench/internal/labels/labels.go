// Package labels holds the rules that turn a repository's history into
// retrieval judgements: which issues a change fixed, which of its files count
// as answers, and which snapshot a query may be asked against.
package labels

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	fixRefs  = regexp.MustCompile(`(?i)\b(?:fix(?:es|ed)?|close[sd]?|resolve[sd]?)\b:?[ \t]+(#\d+(?:(?:[ \t]*,[ \t]*(?:and[ \t]+)?|[ \t]+and[ \t]+)#\d+)*)`)
	issueRef = regexp.MustCompile(`#(\d+)`)
)

// FixedIssues returns the issues of the same repository that msg says it fixes.
func FixedIssues(msg string) []int {
	var out []int
	for _, m := range fixRefs.FindAllStringSubmatch(msg, -1) {
		for _, r := range issueRef.FindAllStringSubmatch(m[1], -1) {
			n, err := strconv.Atoi(r[1])
			if err == nil && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// Answers keeps the hand-written, non-test Go files among the changed paths.
func Answers(changed []string) []string {
	var out []string
	for _, p := range changed {
		base := path.Base(p)
		dirs := "/" + path.Dir(p) + "/"
		switch {
		case !strings.HasSuffix(base, ".go"),
			strings.HasSuffix(base, "_test.go"),
			strings.HasSuffix(base, ".pb.go"),
			strings.HasSuffix(base, "_gen.go"),
			strings.HasPrefix(base, "zz_generated"),
			strings.Contains(dirs, "/vendor/"),
			strings.Contains(dirs, "/testdata/"):
		default:
			out = append(out, p)
		}
	}
	return out
}

// PythonAnswers keeps the non-test Python files among the changed paths.
func PythonAnswers(changed []string) []string {
	var out []string
	for _, p := range changed {
		base := path.Base(p)
		dirs := "/" + path.Dir(p) + "/"
		switch {
		case !strings.HasSuffix(base, ".py"),
			strings.HasPrefix(base, "test_"),
			strings.HasSuffix(base, "_test.py"),
			base == "conftest.py",
			strings.Contains(dirs, "/tests/"),
			strings.Contains(dirs, "/test/"),
			strings.Contains(dirs, "/vendor/"),
			strings.Contains(dirs, "/node_modules/"),
			strings.Contains(dirs, "/docs/"),
			strings.Contains(dirs, "/examples/"):
		default:
			out = append(out, p)
		}
	}
	return out
}

// Assign picks the newest snapshot (snaps is oldest first) that is an ancestor
// of the fix's first parent, so no snapshot contains the fix it is asked about.
func Assign(fixParent string, snaps []string, isAncestor func(a, b string) bool) (string, bool) {
	for i := len(snaps) - 1; i >= 0; i-- {
		if isAncestor(snaps[i], fixParent) {
			return snaps[i], true
		}
	}
	return "", false
}

// Query is the text searched for: the issue's title and the first 1000 bytes of
// its body.
func Query(title, body string) string {
	if len(body) > 1000 {
		n := 1000
		for n > 0 && !utf8.RuneStart(body[n]) {
			n--
		}
		body = body[:n]
	}
	return title + "\n" + body
}
