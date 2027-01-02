package main

import (
	"context"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/shramanb113/ZENITH/gen/go/zenithproto"
	"github.com/shramanb113/ZENITH/internal/serve/server"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// The diagnostic runs end to end against a real server that wants a key.
func TestDiagnosticAgainstAServer(t *testing.T) {
	db, err := zenith.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := grpc.NewServer(grpc.UnaryInterceptor(server.KeyAuthUnary("k")))
	zenithproto.RegisterSearchServiceServer(s, &server.ZenithServer{DB: db})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(lis)
	defer s.Stop()

	t.Setenv("ZENITH_KEY", "k")
	oldArgs, oldOut := os.Args, os.Stdout
	defer func() { os.Args, os.Stdout = oldArgs, oldOut }()
	os.Args = []string{"client", lis.Addr().String()}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	main()
	w.Close()
	out := <-done

	for _, d := range corpus {
		if text, found, err := db.Get(d.id); err != nil || !found || text != d.text {
			t.Errorf("%s not indexed: %v %v", d.id, found, err)
		}
	}
	for _, q := range suite {
		if !strings.Contains(out, q.query) {
			t.Errorf("report lacks query %q", q.query)
		}
	}
	// An exact phrase from one document must rank it first.
	res, err := db.Search(context.Background(), suite[0].query)
	if err != nil || len(res) == 0 || res[0].ID != suite[0].expected {
		t.Errorf("first query: %v %v", res, err)
	}
	if !strings.Contains(out, "PASS") {
		t.Errorf("no query passed:\n%s", out)
	}
}

func TestVerdicts(t *testing.T) {
	for want, r := range map[string]result{
		"ERROR":  {err: context.Canceled},
		"PASS":   {rank: 1},
		"RANK 3": {rank: 3},
		"MISS":   {rank: -1},
	} {
		if got := r.verdict(); !strings.Contains(got, want) {
			t.Errorf("verdict = %q, want %s", got, want)
		}
	}
}
