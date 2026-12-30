package index

import (
	"errors"
	"strings"
	"testing"
)

// A key the operator does not read must be an error: {"op":"range","lte":100}
// used to match every number.
func TestParseFilterSpec_RejectsKeysTheOperatorDoesNotRead(t *testing.T) {
	for name, c := range map[string]struct{ in, key string }{
		"misspelled bound":  {`{"op":"range","field":"price","lte":100}`, "lte"},
		"value on range":    {`{"op":"range","field":"price","value":100}`, "value"},
		"bound on eq":       {`{"op":"eq","field":"a","value":1,"max":3}`, "max"},
		"value on in":       {`{"op":"in","field":"a","value":"x"}`, "value"},
		"value on exists":   {`{"op":"exists","field":"a","value":1}`, "value"},
		"field on and":      {`{"op":"and","field":"a","args":[]}`, "field"},
		"filters for args":  {`{"op":"or","filters":[]}`, "filters"},
		"anything on none":  {`{"op":"none","field":"a"}`, "field"},
		"misspelled value":  {`{"op":"eq","field":"a","val":1}`, "val"},
		"wrong case":        {`{"op":"range","field":"price","Max":100}`, "Max"},
		"wrong case op":     {`{"OP":"range","field":"price","lte":100}`, "OP"},
		"nested in and/not": {`{"op":"and","args":[{"op":"not","args":[{"op":"range","field":"p","gte":1}]}]}`, "gte"},
	} {
		_, err := ParseFilterSpec([]byte(c.in))
		if !errors.Is(err, ErrInvalidFilter) {
			t.Errorf("%s: %s: err = %v, want ErrInvalidFilter", name, c.in, err)
			continue
		}
		if want := `unknown key "` + c.key + `"`; !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %q does not contain %q", name, err, want)
		}
	}
}

func TestParseFilterSpec_AcceptsEveryDocumentedShape(t *testing.T) {
	for _, in := range []string{
		`{"op":"eq","field":"a","value":1}`,
		`{"op":"in","field":"a","values":["x"]}`,
		`{"op":"in","field":"a"}`,
		`{"op":"range","field":"a","min":1,"max":2}`,
		`{"op":"range","field":"a","min":null,"max":2}`,
		`{"op":"prefix","field":"a","value":"x"}`,
		`{"op":"contains","field":"a","value":"x"}`,
		`{"op":"exists","field":"a"}`,
		`{"op":"none"}`,
		`{"op":"and"}`,
		`{"op":"or","args":[{"op":"exists","field":"a"}]}`,
		`{"op":"not","args":[{"op":"exists","field":"a"}]}`,
	} {
		if _, err := ParseFilterSpec([]byte(in)); err != nil {
			t.Errorf("%s: %v", in, err)
		}
	}
}
