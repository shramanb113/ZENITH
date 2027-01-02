package webui

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"
)

// Running is a dashboard serving in the background.
type Running struct {
	URL string // opens the dashboard; holds this run's secret
	srv *http.Server
	end context.CancelFunc
}

// Start serves the dashboard on 127.0.0.1 and no other address. port 0 takes a
// free one. The caller stops it with Stop.
func Start(cfg Config, port int) (*Running, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return nil, err
	}
	p := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	ctx, end := context.WithCancel(context.Background())
	ui := New(cfg)
	srv := &http.Server{
		Handler:           ui.Handler(p),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		// Stopping cancels the requests still running.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			cfg.logger().Error("ui: serving", "error", err)
		}
	}()
	return &Running{URL: ui.Link(p), srv: srv, end: end}, nil
}

// Stop ends the server. It may be called more than once.
func (r *Running) Stop() error {
	r.end()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.srv.Shutdown(ctx); err != nil {
		return r.srv.Close()
	}
	return nil
}
