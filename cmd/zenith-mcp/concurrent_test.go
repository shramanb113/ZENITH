package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// A long write must not hold up pings and searches; writes keep their order.
func TestSlowWriteDoesNotFreezeTheServer(t *testing.T) {
	release := make(chan struct{})
	var order []string
	s := &server{name: "t", version: "0", handlers: map[string]toolHandler{
		"upsert_document": func(context.Context, json.RawMessage) (string, bool) {
			<-release
			order = append(order, "first")
			return "ok", false
		},
		"delete_document": func(context.Context, json.RawMessage) (string, bool) {
			order = append(order, "second")
			return "ok", false
		},
		"search_collection": func(context.Context, json.RawMessage) (string, bool) { return "found", false },
	}}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.run(context.Background(), inR, outW); outW.Close() }()

	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	go io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"upsert_document","arguments":{}}}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"delete_document","arguments":{}}}
{"jsonrpc":"2.0","id":3,"method":"ping"}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search_collection","arguments":{}}}
`)
	answered := ""
	for range 2 {
		select {
		case l := <-lines:
			answered += l
		case <-time.After(5 * time.Second):
			t.Fatalf("nothing answered while a write was running; got %q", answered)
		}
	}
	if !strings.Contains(answered, `"id":3`) || !strings.Contains(answered, `"id":4`) {
		t.Fatalf("want the ping and the search, got %q", answered)
	}
	close(release)
	inW.Close()
	for range lines {
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "first,second" {
		t.Errorf("writes ran as %v", order)
	}
}
