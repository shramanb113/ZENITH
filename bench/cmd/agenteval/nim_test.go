package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The server is on the loopback address; nothing leaves the machine.
func TestNIMLoop(t *testing.T) {
	var bodies []string
	replies := []string{
		"busy",
		`{"choices":[{"finish_reason":"tool_calls","message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"grep","arguments":"{\"pattern\":\"marmalade\"}"}}]}}],"usage":{"prompt_tokens":100,"completion_tokens":10}}`,
		`{"choices":[{"finish_reason":"stop","message":{"content":"42"}}],"usage":{"prompt_tokens":200,"completion_tokens":5}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reply := replies[0]
		replies = replies[1:]
		if reply == "busy" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()

	n := newNIM("test-key")
	n.url, n.interval, n.backoff = srv.URL, 0, 1
	r := testRunner(t, n, 0)
	r.budget.maxRequests, r.budget.maxTokens = 2, 1_000_000
	res, err := r.ask(context.Background(), question{ID: "q", Question: "?"}, armGrep)
	if err != nil {
		t.Fatal(err)
	}
	if res.Answer != "42" || res.Stop != "end_turn" || res.Turns != 2 || res.Usage.Input != 300 || res.Usage.Output != 15 {
		t.Fatalf("%+v", res)
	}
	last := bodies[len(bodies)-1]
	for _, want := range []string{`"role":"system"`, `"role":"tool"`, `"tool_call_id":"c1"`, `marmalade setting is 42`, `"parameters":{`} {
		if !strings.Contains(last, want) {
			t.Errorf("request lacks %s: %s", want, last)
		}
	}
	// Both requests of the cap are used: nothing more is sent.
	sent := len(bodies)
	if _, err := r.ask(context.Background(), question{ID: "q2", Question: "?"}, armGrep); !errors.Is(err, errBudget) || len(bodies) != sent {
		t.Fatalf("request cap: err %v, %d requests sent", err, len(bodies)-sent)
	}
}

func TestNIMWrongKeyStopsTheRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	n := newNIM("wrong")
	n.url, n.interval = srv.URL, 0
	r := testRunner(t, n, 0)
	r.budget.maxRequests, r.budget.maxTokens = 2, 1_000_000
	var want *refused
	if _, err := r.ask(context.Background(), question{ID: "q", Question: "?"}, armGrep); !errors.As(err, &want) {
		t.Fatalf("err %v", err)
	}
}

func TestTokenCapStopsBeforeTheRequest(t *testing.T) {
	f := &fakeModel{script: []string{final}}
	r := testRunner(t, f, 0)
	r.budget.maxRequests, r.budget.maxTokens = 10, maxOutput // no room for the input
	if _, err := r.ask(context.Background(), question{ID: "q", Question: "?"}, armGrep); !errors.Is(err, errBudget) || len(f.requests) != 0 {
		t.Fatalf("err %v, %d requests sent", err, len(f.requests))
	}
}
