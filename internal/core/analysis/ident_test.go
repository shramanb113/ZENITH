package analysis

import (
	"reflect"
	"testing"
)

func TestIdentifiers(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"ERR_TOKEN_EXPIRED", []string{"ERR_TOKEN_EXPIRED"}},
		{"fmt.Errorf", []string{"fmt.Errorf"}},
		{"newBackend", []string{"newBackend"}},
		{"IndexPDF", []string{"IndexPDF"}},
		{"utf8", []string{"utf8"}},
		{"Token", nil},
		{"the", nil},
		{`"quoted_one"`, nil},
		{`why does "a_quoted" fail with retry_count?`, []string{"retry_count"}},
		{`unpaired "snake_case`, []string{"snake_case"}},
		// In a pasted question quoted words are ordinary words.
		{"it fails\nwith \"a_quoted\"", []string{"a_quoted"}},
		// Punctuation around a token is not part of it.
		{"call fmt.Errorf(err), then newBackend().", []string{"fmt.Errorf", "newBackend"}},
		{"see the end. Then stop", nil},
		// Too short, all capitals, or no letter at all.
		{"a_b e.g. v2 HTTP 3.14159 1,000 2024 10_000", nil},
		{"retry_count retry_count", []string{"retry_count"}},
	} {
		if got := Identifiers(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Identifiers(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
