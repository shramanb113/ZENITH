package webui

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func ask(h http.Handler, method, target string, change ...func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.Host = testHost
	for _, f := range change {
		f(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// local is the path and query of one of the server's links.
func local(t *testing.T, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil || u.Host != testHost || len(u.Query().Get("token")) < 26 {
		t.Fatalf("link %q", link)
	}
	return u.RequestURI()
}

func cookie(c *http.Cookie) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(c) }
}

func TestAuth_NothingWithoutTheSecret(t *testing.T) {
	s := New(Config{})
	h := s.Handler("7710")
	wrong := &http.Cookie{Name: "zenith_ui_7710", Value: "guess"}
	bearer := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Authorization", v) }
	}
	for name, change := range map[string]func(*http.Request){
		"nothing":      func(*http.Request) {},
		"wrong cookie": cookie(wrong),
		"wrong bearer": bearer("Bearer guess"),
		"empty bearer": bearer("Bearer "),
		"other port":   cookie(&http.Cookie{Name: "zenith_ui_7711", Value: s.secret}),
	} {
		for _, target := range []string{"/", "/?q=x", "/?token=guess", "/?token=", "/style.css", "/_gothic/runtime.js", "/nothing-here"} {
			w := ask(h, "GET", target, change)
			if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "link") || len(w.Result().Cookies()) != 0 {
				t.Errorf("%s: GET %s: status %d: %s", name, target, w.Code, w.Body)
			}
		}
		w := post(h, "AddFolder", map[string]string{"path": "x"}, change)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: a call got status %d", name, w.Code)
		}
	}
	if w := ask(h, "GET", "/style.css", bearer("Bearer "+s.secret)); w.Code != 200 {
		t.Errorf("bearer: status %d", w.Code)
	}
}

func TestAuth_LinkBecomesACookie(t *testing.T) {
	s := New(Config{})
	h := s.Handler("7710")
	link := s.Link("7710")
	for range 2 { // the printed link keeps working
		w := ask(h, "GET", local(t, link)+"&c=notes&q=a+b")
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/?c=notes&q=a+b" {
			t.Fatalf("status %d to %q", w.Code, w.Header().Get("Location"))
		}
		got := w.Result().Cookies()
		if len(got) != 1 {
			t.Fatalf("cookies %v", got)
		}
		c := got[0]
		if c.Name != "zenith_ui_7710" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
			t.Errorf("cookie %s", c)
		}
		if w := ask(h, "GET", "/style.css", cookie(c)); w.Code != 200 {
			t.Errorf("with the cookie: status %d", w.Code)
		}
	}
	if w := ask(h, "GET", local(t, link)); w.Header().Get("Location") != "/" {
		t.Errorf("redirected to %q", w.Header().Get("Location"))
	}
	if New(Config{}).Link("7710") == link {
		t.Error("two runs have the same secret")
	}
}

// The link a browser is started with is on its command line, which other users
// of the machine may read, so it works once.
func TestAuth_LaunchLinkWorksOnce(t *testing.T) {
	s := New(Config{})
	h := s.Handler("7710")
	launch := local(t, s.LaunchLink("7710"))
	if strings.Contains(launch, s.secret) {
		t.Fatal("the launch link holds the secret")
	}
	w := ask(h, "GET", launch)
	if w.Code != http.StatusSeeOther || len(w.Result().Cookies()) != 1 {
		t.Fatalf("first use: status %d", w.Code)
	}
	session := w.Result().Cookies()[0]
	if w := ask(h, "GET", launch); w.Code != http.StatusUnauthorized {
		t.Errorf("second use: status %d", w.Code)
	}
	// The browser that did use it, reloading the address, stays in.
	if w := ask(h, "GET", launch, cookie(session)); w.Code != http.StatusSeeOther {
		t.Errorf("reload: status %d", w.Code)
	}
}

func TestAuth_LaunchLinkIsUsedUpBySignedInBrowserToo(t *testing.T) {
	s := New(Config{})
	h := s.Handler("7710")
	launch := local(t, s.LaunchLink("7710"))
	w := ask(h, "GET", launch, cookie(&http.Cookie{Name: "zenith_ui_7710", Value: s.secret}))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("signed in: status %d", w.Code)
	}
	if w := ask(h, "GET", launch); w.Code != http.StatusUnauthorized {
		t.Errorf("the launch link worked again: status %d", w.Code)
	}
}
