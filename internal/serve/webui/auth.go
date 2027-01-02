package webui

import (
	"crypto/rand"
	"crypto/subtle"
	"net/http"
	"strings"
)

// Link is the address that opens the dashboard served on port. It holds the
// secret of this run: show it to whoever started the dashboard, and log it
// nowhere.
func (s *Server) Link(port string) string {
	return "http://127.0.0.1:" + port + "/?token=" + s.secret
}

// LaunchLink is an address that works once, for starting a browser with: other
// users of the machine may be able to read a program's arguments. A new one
// replaces the last.
func (s *Server) LaunchLink(port string) string {
	token := rand.Text()
	s.mu.Lock()
	s.launch = token
	s.mu.Unlock()
	return "http://127.0.0.1:" + port + "/?token=" + token
}

func same(a, b string) bool {
	return b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// useLaunch reports whether token is the unused launch token, and uses it up.
func (s *Server) useLaunch(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !same(token, s.launch) {
		return false
	}
	s.launch = ""
	return true
}

// auth lets in a request with the session cookie or the secret as a bearer
// token, and trades a link's ?token= for the cookie.
func (s *Server) auth(port string, next http.Handler) http.Handler {
	// Cookies are shared by all ports of a host, so the name tells two
	// dashboards apart.
	name := "zenith_ui_" + port
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signedIn := false
		if c, err := r.Cookie(name); err == nil {
			signedIn = same(c.Value, s.secret)
		}
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			signedIn = signedIn || same(bearer, s.secret)
		}
		q := r.URL.Query()
		if r.Method == http.MethodGet && r.URL.Path == "/" && q.Has("token") {
			token := q.Get("token")
			// First, so that the launch link is used up even by a signed-in browser.
			used := s.useLaunch(token)
			if used || signedIn || same(token, s.secret) {
				http.SetCookie(w, &http.Cookie{Name: name, Value: s.secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				// Out of the address bar and the history.
				q.Del("token")
				to := "/"
				if len(q) > 0 {
					to += "?" + q.Encode()
				}
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, to, http.StatusSeeOther)
				return
			}
		}
		if !signedIn {
			http.Error(w, "not signed in: open the link printed where the dashboard was started (it ends in ?token=...)", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
