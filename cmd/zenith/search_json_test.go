package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func runSearchJSON(t *testing.T, query string, max, offset int) string {
	t.Helper()
	prev := searchFlags
	t.Cleanup(func() { searchFlags = prev })
	searchFlags.showAll = true
	searchFlags.json = true
	searchFlags.maxResults = max
	searchFlags.offset = offset

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = io.Copy(&out, r); close(done) }()
	os.Stdout = w
	err = searchCmd.RunE(searchCmd, []string{query})
	os.Stdout = old
	w.Close()
	<-done
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestSearch_JSONOutput(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "refunds.txt"), "Customer refunds policy and eligibility details.")
	writeFile(t, filepath.Join(docs, "shipping.txt"), "Shipping refunds take five business days.")
	writeFile(t, filepath.Join(docs, "warranty.txt"), "Warranty refunds apply to defective hardware.")
	runIndex(t, docs)

	raw := runSearchJSON(t, "refunds", 10, 0)
	var all searchJSONOutput
	if err := json.Unmarshal([]byte(raw), &all); err != nil {
		t.Fatalf("invalid JSON: %v\nraw:\n%s", err, raw)
	}
	if all.Total != 3 || len(all.Results) != 3 {
		t.Fatalf("got total=%d len(results)=%d, want 3 and 3\nraw:\n%s", all.Total, len(all.Results), raw)
	}
	for i, res := range all.Results {
		if res.ID == "" || res.Text == "" {
			t.Fatalf("result[%d] missing id or text: %+v", i, res)
		}
	}

	// --max and --offset still work.
	rawPage := runSearchJSON(t, "refunds", 1, 1)
	var page searchJSONOutput
	if err := json.Unmarshal([]byte(rawPage), &page); err != nil {
		t.Fatalf("invalid paged JSON: %v\nraw:\n%s", err, rawPage)
	}
	if page.Total != 3 || len(page.Results) != 1 || page.Results[0].ID != all.Results[1].ID {
		t.Fatalf("paged result = %+v, want total=3 and second item %q", page, all.Results[1].ID)
	}

	// Empty match is still valid JSON with an empty array (never null).
	rawEmpty := runSearchJSON(t, "xyznonexistenttoken", 10, 0)
	var empty searchJSONOutput
	if err := json.Unmarshal([]byte(rawEmpty), &empty); err != nil {
		t.Fatalf("invalid empty JSON: %v\nraw:\n%s", err, rawEmpty)
	}
	if empty.Total != 0 || empty.Results == nil || len(empty.Results) != 0 {
		t.Fatalf("empty result = %+v, want total=0 and []", empty)
	}
}
