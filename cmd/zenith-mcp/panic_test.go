package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Tool calls are answered on goroutines: a panic in one fails that call only.
func TestAPanickingToolCallIsAnError(t *testing.T) {
	boom := func(context.Context, json.RawMessage) (string, bool) { panic("tool") }
	s := &server{handlers: map[string]toolHandler{"search": boom, "upsert_document": boom}}
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search"}}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"upsert_document"}}
`
	var out bytes.Buffer
	if err := s.run(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), `"code":-32603`); n != 2 {
		t.Errorf("%d error replies: %s", n, out.String())
	}
}
