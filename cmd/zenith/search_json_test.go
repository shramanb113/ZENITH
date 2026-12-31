package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runSearchCapture(t *testing.T, args []string, configure func()) (string, error) {
	t.Helper()
	prev := searchFlags
	t.Cleanup(func() { searchFlags = prev })
	configure()

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = io.Copy(&out, r); close(done) }()
	os.Stdout = w
	err = searchCmd.RunE(searchCmd, args)
	os.Stdout = old
	w.Close()
	<-done
	r.Close()
	return out.String(), err
}

func runSearchJSON(t *testing.T, query string, max, offset int) string {
	t.Helper()
	raw, err := runSearchCapture(t, []string{query}, func() {
		searchFlags.showAll = true
		searchFlags.json = true
		searchFlags.maxResults = max
		searchFlags.offset = offset
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSearch_JSONOutput(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "refunds.txt"), "Customer refunds policy: amount < 100 & eligible.")
	writeFile(t, filepath.Join(docs, "shipping.txt"), "Shipping refunds take five business days.")
	writeFile(t, filepath.Join(docs, "warranty.txt"), "Warranty refunds apply to defective hardware.")
	runIndex(t, docs)

	type expectedResult struct {
		ID        string   `json:"id"`
		Relevance *float64 `json:"relevance"`
		Text      string   `json:"text"`
	}
	type expectedOutput struct {
		Results []expectedResult `json:"results"`
		Total   *int             `json:"total"`
	}

	raw := runSearchJSON(t, "refunds", 10, 0)
	if strings.Contains(raw, `\u003c`) || strings.Contains(raw, `\u0026`) {
		t.Fatalf("expected unescaped HTML characters in JSON output:\n%s", raw)
	}
	var all expectedOutput
	if err := json.Unmarshal([]byte(raw), &all); err != nil {
		t.Fatalf("invalid JSON: %v\nraw:\n%s", err, raw)
	}
	if all.Total == nil || *all.Total != 3 || len(all.Results) != 3 {
		t.Fatalf("got total=%v len(results)=%d, want 3 and 3\nraw:\n%s", all.Total, len(all.Results), raw)
	}
	for i, res := range all.Results {
		if res.ID == "" || res.Text == "" || res.Relevance == nil {
			t.Fatalf("result[%d] missing id, text, or relevance: %+v", i, res)
		}
	}

	// --max and --offset still work.
	rawPage := runSearchJSON(t, "refunds", 1, 1)
	var page expectedOutput
	if err := json.Unmarshal([]byte(rawPage), &page); err != nil {
		t.Fatalf("invalid paged JSON: %v\nraw:\n%s", err, rawPage)
	}
	if page.Total == nil || *page.Total != 3 || len(page.Results) != 1 || page.Results[0].ID != all.Results[1].ID {
		t.Fatalf("paged result = %+v, want total=3 and second item %q", page, all.Results[1].ID)
	}

	// Empty match is still valid JSON with an empty array (never null).
	rawEmpty := runSearchJSON(t, "xyznonexistenttoken", 10, 0)
	var empty expectedOutput
	if err := json.Unmarshal([]byte(rawEmpty), &empty); err != nil {
		t.Fatalf("invalid empty JSON: %v\nraw:\n%s", err, rawEmpty)
	}
	if empty.Total == nil || *empty.Total != 0 || empty.Results == nil || len(empty.Results) != 0 {
		t.Fatalf("empty result = %+v, want total=0 and []", empty)
	}
}

func TestSearch_JSONRejectsUnsupportedCombinations(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "refunds.txt"), "Customer refunds policy.")
	runIndex(t, docs)

	cases := []struct {
		name      string
		args      []string
		configure func()
	}{
		{
			name: "facet-only without query",
			args: nil,
			configure: func() {
				searchFlags.json = true
				searchFlags.facets = []string{"source"}
			},
		},
		{
			name: "query with facets",
			args: []string{"refunds"},
			configure: func() {
				searchFlags.json = true
				searchFlags.facets = []string{"source"}
			},
		},
		{
			name: "query with explain",
			args: []string{"refunds"},
			configure: func() {
				searchFlags.json = true
				searchFlags.explain = true
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runSearchCapture(t, tc.args, tc.configure)
			if err == nil {
				t.Fatalf("expected error for %s, got nil (stdout: %q)", tc.name, out)
			}
			if out != "" {
				t.Fatalf("expected empty stdout on error for %s, got %q", tc.name, out)
			}
		})
	}
}
