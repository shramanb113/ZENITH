package autostart

import (
	"strings"
	"testing"
)

var testArgs = []string{"--embedder=ollama", `--embed-doc-prefix=a "b" $HOME 50% c:\d <&>: `, "--db=/home/a b/z.db"}

func TestServiceContentQuotesArguments(t *testing.T) {
	got := serviceContent("/opt/my apps/$z%/zenith", testArgs)
	want := `ExecStart="/opt/my apps/$z%%/zenith" watch start "--embedder=ollama" ` +
		`"--embed-doc-prefix=a \"b\" $$HOME 50%% c:\\d <&>: " "--db=/home/a b/z.db"` + "\n"
	if !strings.Contains(got, want) {
		t.Errorf("unit has no line\n%s\ngot:\n%s", want, got)
	}
}

func TestPlistContentListsArguments(t *testing.T) {
	got := plistContent("/Users/a&b/zenith", testArgs)
	for _, want := range []string{
		"<string>/Users/a&amp;b/zenith</string>",
		"<string>start</string>\n        <string>--embedder=ollama</string>",
		"<string>--embed-doc-prefix=a &#34;b&#34; $HOME 50% c:\\d &lt;&amp;&gt;: </string>",
		"<string>--db=/home/a b/z.db</string>\n    </array>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plist lacks %q:\n%s", want, got)
		}
	}
}
