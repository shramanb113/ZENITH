package webui

import (
	"net"
	"net/url"
	"testing"
)

// Stopped at once, before the serving goroutine has run, the port is still
// closed when Stop returns.
func TestStop_ClosesThePortAtOnce(t *testing.T) {
	for range 200 {
		r, err := Start(Config{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Stop(); err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(r.URL)
		if err != nil {
			t.Fatal(err)
		}
		if c, err := net.Dial("tcp", u.Host); err == nil {
			c.Close()
			t.Fatal("still listening after Stop")
		}
	}
}
