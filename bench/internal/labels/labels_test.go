package labels

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFixedIssues(t *testing.T) {
	for msg, want := range map[string][]int{
		"Fixes #12":                    {12},
		"closes #3, #4":                {3, 4},
		"Resolved: #7 and #8":          {7, 8},
		"fix #1\n\nalso closes #2":     {1, 2},
		"Fixes #5, fixes #5":           {5},
		"see #9":                       nil,
		"fixes other/repo#5":           nil,
		"prefixes #10 are not a fix":   nil,
		"This fixes the bug in #11":    nil,
	} {
		if got := FixedIssues(msg); !reflect.DeepEqual(got, want) {
			t.Errorf("FixedIssues(%q) = %v, want %v", msg, got, want)
		}
	}
}

func TestAnswers(t *testing.T) {
	got := Answers([]string{
		"internal/a.go", "internal/a_test.go", "vendor/x/y.go", "a/testdata/z.go", "api/v1.pb.go",
		"pkg/zz_generated.deepcopy.go", "kind_gen.go", "README.md", "main.go",
	})
	if want := []string{"internal/a.go", "main.go"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Answers = %v, want %v", got, want)
	}
}

func TestAssign(t *testing.T) {
	// Snapshots oldest first; the history is linear: s1 < c < s2 < d < s3.
	order := map[string]int{"root": 0, "s1": 1, "c": 2, "s2": 3, "d": 4, "s3": 5}
	isAncestor := func(a, b string) bool { return order[a] <= order[b] }
	snaps := []string{"s1", "s2", "s3"}
	for parent, want := range map[string]string{"c": "s1", "s2": "s2", "d": "s2", "root": ""} {
		got, ok := Assign(parent, snaps, isAncestor)
		if got != want || ok != (want != "") {
			t.Errorf("Assign(%q) = %q, %v; want %q", parent, got, ok, want)
		}
	}
}

func TestQuery(t *testing.T) {
	if got := Query("Title", "body"); got != "Title\nbody" {
		t.Fatalf("Query = %q", got)
	}
	got := Query("T", strings.Repeat("é", 2000))
	if len(got) > 1002 || !utf8.ValidString(got) {
		t.Fatalf("len %d, valid %v", len(got), utf8.ValidString(got))
	}
}
