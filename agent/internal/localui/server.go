// Package localui serves the localhost-only control page. It shows the API key
// (full access to the PC), so every request is Host-checked and token-gated.
package localui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"time"

	"mpc/internal/activity"
)

//go:embed page.html
var pageSrc string

var pageTmpl = template.Must(template.New("page").Parse(pageSrc))

// State is what the page renders. Status: setup|connecting|connected|offline|replaced|unauthorized|paused.
// Notice is a Turkish message for the user ("" when there is none). NeedsRelay: no relay URL is
// configured yet, so the page asks for the user's own relay.
type State struct {
	Status                                    string
	Paused, Accepted                          bool
	NeedsRelay                                bool
	RelayURL                                  string
	MCPURL, HeaderBaseURL, OpenAPIURL, APIKey string
	Notice                                    string
}

// Actions are wired by main; localui knows nothing about tunnel/registry/config.
type Actions struct {
	State         func() State
	Accept        func() error
	Pause, Resume func()
	RotateKey     func() error
	SetRelay      func(url string) error // error text is Turkish and shown on the page
}

const (
	cookieName = "mpc_t"
	tokenHdr   = "X-Mpc-Token"
)

type server struct {
	log   *activity.Log
	a     Actions
	token string
	port  string
	done  chan struct{}
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *server) tokenOK(v string) bool {
	return subtle.ConstantTimeCompare([]byte(v), []byte(s.token)) == 1
}

func (s *server) cookieOrHeaderOK(r *http.Request) bool {
	if c, err := r.Cookie(cookieName); err == nil && s.tokenOK(c.Value) {
		return true
	}
	return s.tokenOK(r.Header.Get(tokenHdr))
}

func (s *server) hostOK(h string) bool {
	return h == "127.0.0.1:"+s.port || h == "localhost:"+s.port
}

// Start listens on 127.0.0.1:0 and returns the URL (with token) and a stop func.
func Start(log *activity.Log, a Actions) (string, func(), error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	s := &server{log: log, a: a, token: randHex(16), port: port, done: make(chan struct{})}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.page)
	mux.HandleFunc("/api/state", s.state)
	mux.HandleFunc("/api/activity", s.activity)
	mux.HandleFunc("/api/relay", s.setRelay)
	for name, fn := range map[string]func() error{
		"accept": a.Accept,
		"pause":  func() error { a.Pause(); return nil },
		"resume": func() error { a.Resume(); return nil },
		"rotate": a.RotateKey,
	} {
		mux.HandleFunc("/api/"+name, s.post(fn))
	}

	srv := &http.Server{Handler: s.guard(mux), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	stop := func() {
		select {
		case <-s.done:
			return
		default:
			close(s.done) // ends SSE streams
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			_ = srv.Close()
		}
	}
	return "http://127.0.0.1:" + port + "/?t=" + s.token, stop, nil
}

// guard enforces the Host check first, then sets hardening headers. Never sets CORS headers.
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostOK(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func forbid(w http.ResponseWriter) { http.Error(w, "forbidden", http.StatusForbidden) }

func (s *server) page(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.tokenOK(r.URL.Query().Get("t")) && !s.cookieOrHeaderOK(r) {
		forbid(w)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	nonce := randHex(16)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+
		"'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; object-src 'none'")
	_ = pageTmpl.Execute(w, map[string]string{"Token": s.token, "Nonce": nonce})
}

func (s *server) state(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.cookieOrHeaderOK(r) {
		forbid(w)
		return
	}
	writeJSON(w, http.StatusOK, s.a.State())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *server) post(fn func() error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.tokenOK(r.Header.Get(tokenHdr)) { // header only: cookies are sent cross-site-ish, headers are not
			forbid(w)
			return
		}
		if err := fn(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, s.a.State())
	}
}

// setRelay takes {"url": "..."}. A rejected URL is a 400 with the action's message, so the
// page can show it next to the field.
func (s *server) setRelay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.tokenOK(r.Header.Get(tokenHdr)) {
		forbid(w)
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Geçersiz istek."})
		return
	}
	if err := s.a.SetRelay(in.URL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.a.State())
}

func (s *server) activity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.cookieOrHeaderOK(r) {
		forbid(w)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch, cancel := s.log.Subscribe()
	defer cancel()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	send := func(e activity.Entry) error {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "data: %s\n\n", b)
		fl.Flush()
		return err
	}
	for _, e := range s.log.Recent(100) {
		if send(e) != nil {
			return
		}
	}
	fl.Flush()
	hb := time.NewTicker(25 * time.Second)
	defer hb.Stop()
	for {
		select {
		case e, ok := <-ch:
			if !ok || send(e) != nil {
				return
			}
		case <-hb.C:
			if _, err := fmt.Fprint(w, ": hb\n\n"); err != nil {
				return
			}
			fl.Flush()
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		}
	}
}
