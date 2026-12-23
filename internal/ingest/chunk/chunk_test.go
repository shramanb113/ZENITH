package chunk

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const markdownDoc = `# Install

Get the binary from the releases page and put it on your path.

## Linux

Use the tar archive. Unpack it anywhere you like.

` + "```sh\n# not a heading\ntar xzf zenith.tar.gz\n```" + `

## Windows

Run the installer. It adds the program to your user path.

It does not need administrator rights at all.
`

const goDoc = `package demo

import "fmt"

// Refresh renews a token.
// It fails when the token expired.
func Refresh(t string) error {
	if t == "" {
		return fmt.Errorf("zorblax lease revoked: status 401")
	}

	return nil
}

// Revoke ends a session.
func Revoke(t string) error {
	return fmt.Errorf("revoke %s", t)
}
`

var samples = []string{
	"",
	"one line",
	"   \n\n  leading space then words\n\n\n",
	"\n \t\r\n",
	markdownDoc,
	goDoc,
	strings.ReplaceAll(markdownDoc, "\n", "\r\n"),
	"héllo wörld — 漢字テキスト " + strings.Repeat("é", 300),
	"bad \xff\xfe bytes " + strings.Repeat("\x80", 100),
}

// wordCount is the stub counter: one token per whitespace-separated word.
func wordCount(s string) int { return len(strings.Fields(s)) }

func checkRebuild(t *testing.T, src string, cs []Chunk) {
	t.Helper()
	var b strings.Builder
	end := 0
	for i, c := range cs {
		if c.Start != end || c.End < c.Start || c.End > len(src) {
			t.Fatalf("chunk %d covers [%d,%d), previous ended at %d", i, c.Start, c.End, end)
		}
		if c.Text != src[c.Start:c.End] {
			t.Fatalf("chunk %d: Text is not src[Start:End]", i)
		}
		end = c.End
		b.WriteString(c.Text)
	}
	if b.String() != src {
		t.Fatalf("chunks do not rebuild the source: %q != %q", b.String(), src)
	}
}

func TestSplit_RebuildsExactly(t *testing.T) {
	for _, src := range samples {
		for _, lang := range []Lang{Prose, Markdown, Code, Data} {
			for _, max := range []int{1, 7, 40, 500} {
				checkRebuild(t, src, Split(src, Options{MaxTokens: max, Window: max + 20, Lang: lang, Path: "a/b.go"}))
			}
		}
	}
}

func FuzzSplit(f *testing.F) {
	for _, s := range samples {
		f.Add(s, uint8(5), uint8(1))
	}
	f.Fuzz(func(t *testing.T, src string, max, lang uint8) {
		o := Options{MaxTokens: int(max%60) + 1, Window: int(max%60) + 10, Lang: Lang(lang % 4), Path: "x.md"}
		cs := Split(src, o)
		checkRebuild(t, src, cs)
		if strings.TrimSpace(src) != "" {
			for i, c := range cs {
				if strings.TrimSpace(c.Text) == "" {
					t.Fatalf("chunk %d is whitespace only", i)
				}
			}
		}
	})
}

func TestSplit_NoWhitespaceOnlyChunk(t *testing.T) {
	src := "\n\n\n alpha \n\n\n\n\n beta \n\n\n\n gamma\n\n\n"
	cs := Split(src, Options{MaxTokens: 1, Window: 10})
	if len(cs) != 3 {
		t.Fatalf("got %d chunks, want 3: %q", len(cs), texts(cs))
	}
	for i, c := range cs {
		if strings.TrimSpace(c.Text) == "" {
			t.Fatalf("chunk %d is whitespace only", i)
		}
	}
}

func texts(cs []Chunk) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Text
	}
	return out
}

func TestSplit_RespectsBudget(t *testing.T) {
	long := strings.Repeat(markdownDoc+goDoc, 20)
	for name, count := range map[string]Counter{"estimate": nil, "words": wordCount} {
		measure := count
		if measure == nil {
			measure = Estimate
		}
		for _, max := range []int{3, 25, 120} {
			o := Options{MaxTokens: max, Window: max + 8, Count: count, Lang: Markdown, Path: "docs/guide/install.md"}
			for i, c := range Split(long, o) {
				if n := measure(c.Text); n > max {
					t.Fatalf("%s max %d: chunk %d has %d tokens", name, max, i, n)
				}
				if n := measure(c.Embed); n > o.Window {
					t.Fatalf("%s max %d: chunk %d embeds %d tokens, window %d", name, max, i, n, o.Window)
				}
			}
		}
	}
}

func TestSplit_PrefersStructure(t *testing.T) {
	// A budget that holds any one section but not two.
	cs := Split(markdownDoc, Options{MaxTokens: 30, Window: 60, Count: wordCount, Lang: Markdown})
	var starts []string
	for _, c := range cs {
		line, _, _ := strings.Cut(strings.TrimSpace(c.Text), "\n")
		starts = append(starts, line)
	}
	if want := []string{"# Install", "## Linux", "## Windows"}; !reflect.DeepEqual(starts, want) {
		t.Fatalf("chunks start at %q, want %q", starts, want)
	}

	cs = Split(goDoc, Options{MaxTokens: 40, Window: 70, Count: wordCount, Lang: Code, Path: "demo.go"})
	found := map[string]bool{}
	for _, c := range cs {
		trimmed := strings.TrimSpace(c.Text)
		for _, decl := range []string{"func Refresh", "func Revoke"} {
			if strings.Contains(c.Text, decl) {
				doc := "// " + strings.TrimPrefix(decl, "func ")
				if !strings.Contains(c.Text, doc) {
					t.Fatalf("%s is separated from its doc comment: %q", decl, c.Text)
				}
				if strings.HasPrefix(trimmed, "func ") {
					t.Fatalf("chunk starts at the declaration, not its comment: %q", trimmed)
				}
				found[decl] = true
			}
		}
		// Revoke is short: it must be whole.
		if strings.Contains(c.Text, "func Revoke") && !strings.Contains(c.Text, `"revoke %s", t)`) {
			t.Fatalf("a short function was split: %q", c.Text)
		}
	}
	if len(found) != 2 {
		t.Fatalf("declarations found: %v", found)
	}
}

func TestSplit_FencedHashIsNotAHeading(t *testing.T) {
	src := "# Top\n\n```\n# comment in a fence\nmore words here\n```\n\ntail words follow the fence\n"
	for _, c := range Split(src, Options{MaxTokens: 5, Window: 40, Count: wordCount, Lang: Markdown}) {
		if strings.Contains(c.Heading, "comment") {
			t.Fatalf("fenced line became a heading: %q", c.Heading)
		}
	}
}

func TestSplit_Lines(t *testing.T) {
	src := "\nalpha one\nbeta two\n\ngamma three\ndelta four\n\n"
	want := [][2]int{{2, 3}, {5, 6}}
	for _, s := range []string{src, strings.ReplaceAll(src, "\n", "\r\n")} {
		cs := Split(s, Options{MaxTokens: 4, Window: 10, Count: wordCount})
		var got [][2]int
		for _, c := range cs {
			got = append(got, [2]int{c.Line, c.LineEnd})
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("lines = %v, want %v", got, want)
		}
	}
}

func TestSplit_Heading(t *testing.T) {
	cs := Split(markdownDoc, Options{MaxTokens: 10, Window: 40, Count: wordCount, Lang: Markdown})
	var ok bool
	for _, c := range cs {
		if strings.Contains(c.Text, "administrator rights") {
			ok = c.Heading == "Install > Windows"
		}
	}
	if !ok {
		t.Fatalf("no chunk under Install > Windows: %+v", cs)
	}

	body := strings.Repeat("\ttotal = total + one\n", 30)
	src := "// Sum adds.\nfunc Sum(one int) (total int) {\n" + body + "\treturn\n}\n"
	cs = Split(src, Options{MaxTokens: 20, Window: 60, Count: wordCount, Lang: Code, Path: "sum.go"})
	if len(cs) < 3 {
		t.Fatalf("want several chunks, got %d", len(cs))
	}
	for i, c := range cs {
		if c.Heading != "func Sum(one int) (total int) {" {
			t.Fatalf("chunk %d heading = %q", i, c.Heading)
		}
	}
}

func TestSplit_HugeLine(t *testing.T) {
	for name, src := range map[string]string{
		"words": strings.Repeat("some words é ", 80_000),
		"blob":  strings.Repeat("é7", 350_000),
	} {
		start := time.Now()
		cs := Split(src, Options{MaxTokens: 200, Window: 254, Lang: Code, Path: "min.js"})
		if d := time.Since(start); d > 15*time.Second { // quadratic work would take minutes
			t.Fatalf("%s: took %v", name, d)
		}
		checkRebuild(t, src, cs)
		for i, c := range cs {
			if !utf8.ValidString(c.Text) {
				t.Fatalf("%s: chunk %d is not valid UTF-8", name, i)
			}
			if Estimate(c.Text) > 200 || Estimate(c.Embed) > 254 {
				t.Fatalf("%s: chunk %d does not fit", name, i)
			}
		}
	}
}

func TestSplit_Deterministic(t *testing.T) {
	o := Options{MaxTokens: 17, Window: 30, Lang: Markdown, Path: "a.md"}
	if !reflect.DeepEqual(Split(markdownDoc, o), Split(markdownDoc, o)) {
		t.Fatal("two splits differ")
	}
}

func TestSplit_SmallInputOneChunk(t *testing.T) {
	cs := Split("just a few words\n", Options{MaxTokens: 200, Window: 254})
	want := []Chunk{{Text: "just a few words\n", Embed: "just a few words\n", Start: 0, End: 17, Line: 1, LineEnd: 1}}
	if !reflect.DeepEqual(cs, want) {
		t.Fatalf("got %+v", cs)
	}
	if got := Split("", Options{MaxTokens: 200, Window: 254}); got != nil {
		t.Fatalf("empty input gave %+v", got)
	}
}

func TestEmbed_Context(t *testing.T) {
	src := "# Guide\n\n## Setup\n\nfirst paragraph words here\n\nsecond paragraph words here\n"
	o := Options{MaxTokens: 6, Window: 40, Count: wordCount, Lang: Markdown, Path: "a/b/c/d/e/guide.md"}
	cs := Split(src, o)
	last := cs[len(cs)-1]
	if want := "c/d/e/guide.md\nGuide > Setup\n" + last.Text; last.Embed != want {
		t.Fatalf("Embed = %q, want %q", last.Embed, want)
	}
	if ShortPath(o.Path) != "c/d/e/guide.md" || ShortPath(`x\y.go`) != "x/y.go" || ShortPath("") != "" {
		t.Fatalf("ShortPath: %q", ShortPath(o.Path))
	}

	// A chunk that already starts with its heading does not repeat it.
	whole := Split(src, Options{MaxTokens: 100, Window: 200, Count: wordCount, Lang: Markdown, Path: "guide.md"})
	if want := "guide.md\n" + src; whole[0].Embed != want {
		t.Fatalf("Embed = %q, want %q", whole[0].Embed, want)
	}

	o.NoContext = true
	for _, c := range Split(src, o) {
		if c.Embed != c.Text {
			t.Fatalf("NoContext: Embed = %q", c.Embed)
		}
	}

	// When the window is tight the heading is shortened first, then the path is dropped.
	o.NoContext = false
	o.Window = 7
	cs = Split(src, o)
	last = cs[len(cs)-1]
	if want := "c/d/e/guide.md\nSetup\n" + last.Text; last.Embed != want {
		t.Fatalf("tight window: Embed = %q, want %q", last.Embed, want)
	}
}

func TestLangOf(t *testing.T) {
	for path, want := range map[string]Lang{
		"a.md": Markdown, "a.MDX": Markdown, "a.go": Code, "a.py": Code, "a.ts": Code, "a.rs": Code,
		"a.json": Data, "a.yaml": Data, "a.txt": Prose, "noext": Prose,
	} {
		if got := LangOf(path); got != want {
			t.Errorf("LangOf(%q) = %v, want %v", path, got, want)
		}
	}
}

// A run of text with far more blank space after it than it has bytes must still
// be cut: the middle of the bytes is in the blank space.
func TestSplit_FitsBesideLongBlankRuns(t *testing.T) {
	count := func(s string) int { return len([]rune(strings.Join(strings.Fields(s), ""))) }
	run, blank := strings.Repeat("中", 400), strings.Repeat("\n", 2000)
	for name, src := range map[string]string{
		"blank after":  run + blank,
		"blank before": blank + run,
		"mid document": "a\n\n" + run + blank + "b",
	} {
		cs := Split(src, Options{MaxTokens: 200, Window: 254, Count: count})
		checkRebuild(t, src, cs)
		for i, c := range cs {
			if n := count(c.Text); n > 200 {
				t.Errorf("%s: chunk %d holds %d tokens, want at most 200", name, i, n)
			}
		}
	}
}
