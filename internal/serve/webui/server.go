// Package webui serves the local dashboard behind `zenith ui`: one page, built
// with Gothic, that searches persistent collections and adds folders to them.
// Searching is collections.Manager and DB.Retrieve, the path the HTTP API and
// the MCP server use.
//
// The page can read local files through "Add folder", so the server answers
// only requests addressed to it as this machine (DNS rebinding), that carry the
// secret of this run (other programs and users of the machine), and only calls
// made by its own page (cross-site requests). It must listen on loopback.
package webui

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/metruzanca/gothic"

	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/webui/app"
)

//go:embed style.css
var styleCSS []byte

// icon is the tab icon, inline so that nothing is fetched for it.
const icon = "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 26 26'%3E%3Ccircle cx='13' cy='13' r='12' fill='%23efb72c' stroke='%231f1d18' stroke-width='2'/%3E%3Cpath d='M7 8h12L7 18h12' fill='none' stroke='%231f1d18' stroke-width='3'/%3E%3C/svg%3E"

// Config is what the dashboard serves.
type Config struct {
	Manager *collections.Manager
	Store   Store        // in place of Manager
	Keyword bool         // there is no embedding model
	Log     *slog.Logger // default slog.Default()
}

// Server is the dashboard. It implements app.Procedures.
type Server struct {
	cfg Config
	ana *analysis.StandardAnalyzer

	secret string // lets a request in, for as long as the server runs

	mu     sync.Mutex
	launch string // lets one browser in, once: see LaunchLink

	files map[string]tally // what each collection holds, by id
}

// New builds a Server.
func New(cfg Config) *Server {
	if cfg.Store == nil {
		cfg.Store = managerStore{cfg.Manager}
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Server{cfg: cfg, ana: analysis.NewStandardAnalyzer(), secret: rand.Text(), files: map[string]tally{}}
}

// Handler serves the dashboard to a browser on this machine, which reaches it
// on port.
func (s *Server) Handler(port string) http.Handler {
	var procedures procedureList
	app.RegisterProcedures(&procedures, s)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("GET /style.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(styleCSS)
	})
	mux.Handle("GET "+gothic.FrameworkPrefix+"/{path...}", gothic.Assets())
	mux.Handle("POST "+gothic.FrameworkPrefix+"/rpc/{name}", gothic.RPC(procedures))

	return s.recover(guard(port, policy(gothic.ImportMap()), s.auth(port, mux)))
}

// policy is the page's Content-Security-Policy. The one inline script Gothic
// writes, its import map, is allowed by its hash; nothing else inline runs.
func policy(importMap string) string {
	scripts := "script-src 'self'"
	if _, rest, ok := strings.Cut(importMap, ">"); ok {
		if body, _, ok := strings.Cut(rest, "</script>"); ok {
			sum := sha256.Sum256([]byte(body))
			scripts += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		}
	}
	return "default-src 'none'; " + scripts + "; style-src 'self'; connect-src 'self'; img-src data:; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

// guard refuses what this machine's own page would not send.
func guard(port, csp string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if host != "127.0.0.1:"+port && host != "localhost:"+port {
			http.Error(w, "refused: this dashboard is only reached as 127.0.0.1 or localhost", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			site := r.Header.Get("Sec-Fetch-Site")
			if !strings.EqualFold(r.Header.Get("Origin"), "http://"+host) || (site != "" && site != "same-origin") {
				http.Error(w, "refused: cross-origin request", http.StatusForbidden)
				return
			}
			if !gothic.IsJSONContentType(r.Header.Get("Content-Type")) {
				http.Error(w, "refused: application/json only", http.StatusUnsupportedMediaType)
				return
			}
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// recover answers a panicking request with a 500, as the HTTP server does.
func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			s.cfg.Log.Error("ui: request panicked", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"code":"internal","message":"internal error"}}`))
		}()
		next.ServeHTTP(w, r)
	})
}

// page renders the screen. ?c= picks a collection and ?q= asks a question, so
// an answer has an address.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	overview, err := s.overview(r.Context(), r.URL.Query().Get("c"))
	model := app.Model{Overview: overview, Keyword: s.cfg.Keyword}
	if err != nil {
		model.Error = s.describe(err, overview.Collection).Error()
	}
	if q := r.URL.Query().Get("q"); q != "" && err == nil && overview.Collection != "" {
		model.Query = q
		res, err := s.Search(r.Context(), app.SearchArgs{Collection: overview.Collection, Query: q})
		if err != nil {
			model.Error = err.Error()
		} else {
			model.Result, model.Answered = res, true
		}
	}

	var body bytes.Buffer
	view := gothic.NewAppFunc(func(*http.Request) app.Model { return model })
	if err := view.RenderDocument(&body, r, gothic.Document{
		Title: "ZENITH",
		Icons: []gothic.Icon{{Href: icon, Type: "image/svg+xml"}},
		// The stylesheet is the only thing the page loads besides its scripts.
		Styles: []string{"/style.css"},
	}); err != nil {
		s.cfg.Log.Error("ui: rendering the page", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body.Bytes())
}

// procedureList collects the generated procedures for gothic.RPC.
type procedureList []gothic.Procedure

func (l *procedureList) RegisterProcedure(p gothic.Procedure) { *l = append(*l, p) }
