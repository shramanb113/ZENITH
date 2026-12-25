package main

import (
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Every shape filterHelp teaches a model must be one the server accepts.
func TestFilterHelpExamplesParse(t *testing.T) {
	for _, f := range []string{
		`{"op":"eq","field":"tenant","value":"acme"}`,
		`{"op":"in","field":"tenant","values":["a","b"]}`,
		`{"op":"range","field":"n","min":1,"max":5}`,
		`{"op":"prefix","field":"p","value":"docs/"}`,
		`{"op":"contains","field":"p","value":"refund"}`,
		`{"op":"exists","field":"p"}`,
		`{"op":"not","args":[{"op":"exists","field":"p"}]}`,
		`{"op":"and","args":[{"op":"exists","field":"p"},{"op":"or","args":[{"op":"exists","field":"q"}]}]}`,
	} {
		if _, err := zenith.FilterFromJSON([]byte(f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}
