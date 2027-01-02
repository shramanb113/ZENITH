package sidecar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPanickingRequestIsAnsweredWith500(t *testing.T) {
	h := recoverHTTP(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("handler") }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/collections", nil))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "internal") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestAPanicInTheNamespaceSweepIsSurvived(t *testing.T) {
	var calls atomic.Int64
	s := New(Config{Now: func() time.Time { calls.Add(1); panic("clock") }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx, time.Millisecond) }()
	for i := 0; calls.Load() < 2 && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if calls.Load() < 2 {
		t.Fatalf("the sweep ran %d times", calls.Load())
	}
	s.Close() // the lock is free
}
