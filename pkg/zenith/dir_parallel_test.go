package zenith

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// slowAPI holds every reply until a second after the first request, so that the
// files of a test have queued behind the requests in flight however busy the
// machine is. Without that, quick replies send the next files out one by one.
func slowAPI(t *testing.T, requests *atomic.Int64) string {
	t.Helper()
	queued := make(chan struct{})
	hold := sync.OnceFunc(func() { time.AfterFunc(time.Second, func() { close(queued) }) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		requests.Add(1)
		hold()
		<-queued
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		var data []item
		for i := range req.Input {
			data = append(data, item{i, []float32{1, 0, 0, 0}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func textFiles(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	for i := range n {
		body := fmt.Sprintf("note %d about the ledger", i)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d.txt", i)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestAddDirSharesRequestsBetweenFiles(t *testing.T) {
	var requests atomic.Int64
	db, err := Open(":memory:", WithAPIEmbedder(slowAPI(t, &requests), "m", "k"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rep, err := db.AddDir(context.Background(), textFiles(t, 40))
	if err != nil || rep.Added != 40 || len(rep.Failed) != 0 {
		t.Fatalf("rep = %+v, err = %v", rep, err)
	}
	if n := requests.Load(); n > 20 {
		t.Errorf("requests = %d for 40 files, want files to share them", n)
	}
}

func TestAddDirKeepsTheLimitWhenFilesArriveTogether(t *testing.T) {
	var requests atomic.Int64
	db, err := Open(":memory:", WithAPIEmbedder(slowAPI(t, &requests), "m", "k"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rep, err := db.AddDir(context.Background(), textFiles(t, 40), FileMaxNew(5))
	if !errors.Is(err, ErrIndexFull) {
		t.Fatalf("err = %v, want ErrIndexFull", err)
	}
	if rep.Added > 5 || db.Count() > 5 {
		t.Errorf("added %d, stored %d, limit 5", rep.Added, db.Count())
	}
}
