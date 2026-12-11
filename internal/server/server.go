// Package server serves fh's HTTP API, WebSocket event channel and embedded
// UI on 127.0.0.1. Every request must carry the per-launch token: the browser
// opens /auth?token=…, which trades it for a cookie and redirects to /. A
// client that is not a browser sends it as "Authorization: Bearer <token>".
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Server is one fh HTTP server bound to a listener.
type Server struct {
	token     string
	cookie    string          // name of the cookie that holds token, see New
	launch    string          // random ID of this launch, sent in every snapshot
	origins   map[string]bool // Origin values allowed on /ws and on commands
	http      *http.Server
	mux       *http.ServeMux
	ln        net.Listener
	state     func() map[string]any // extra snapshot fields, e.g. "projects"
	onConnect func()                // runs when a tab opens its event channel
	log       *slog.Logger          // one line per request, see logRequests
	// readOnly maps the path of each read-only route to the credential it
	// takes instead of the token (HandleReadOnly).
	readOnly map[string]string

	mu    sync.Mutex
	conns map[*websocket.Conn]tab // open event channels
}

// tab is one open event channel.
type tab struct {
	notify bool // the tab can show notifications
	// follows says the client asked for one Session's conversation only
	// (?session=, #709): it gets no item, chunk or reset event of another
	// Session. session is that Session; empty follows none.
	follows bool
	session string
}

// wants reports whether t gets ev. Only a conversation event of another
// Session is held back from a client that follows one Session.
func (t tab) wants(ev any) bool {
	if !t.follows {
		return true
	}
	m, ok := ev.(map[string]any)
	if !ok {
		return true
	}
	switch m["type"] {
	case "item", "chunk", "reset":
		return m["session"] == t.session
	}
	return true
}

// New returns a Server that requires token on every request and serves the
// UI from ui. state returns the snapshot fields owned by the rest of fh; it
// may be nil. log gets one line per request; nil logs nothing.
func New(ln net.Listener, token string, ui fs.FS, state func() map[string]any, log *slog.Logger) *Server {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	s := &Server{
		token: token,
		// Browsers scope cookies by host, not port, so with one fixed name
		// every fh on 127.0.0.1 would share one cookie, and signing in to a
		// second instance would sign out the first one's tabs (#133). A
		// restart on the same port still replaces the cookie, so a tab from
		// an older launch there is rejected as a wrong token.
		cookie: fmt.Sprintf("fh_token_%d", port),
		launch: rand.Text(),
		ln:     ln,
		origins: map[string]bool{
			fmt.Sprintf("http://127.0.0.1:%d", port): true,
			fmt.Sprintf("http://localhost:%d", port): true,
		},
		conns:    map[*websocket.Conn]tab{},
		state:    state,
		log:      log,
		readOnly: map[string]string{},
	}
	mux := http.NewServeMux()
	s.mux = mux
	mux.HandleFunc("GET /auth", s.handleAuth)
	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("GET /ws", s.handleWS)
	mux.Handle("GET /", uiHandler(ui))
	s.http = &http.Server{Handler: s.logRequests(s.requireToken(mux))}
	return s
}

// Handle adds a route behind the token check. Call it before Serve.
func (s *Server) Handle(pattern string, h http.HandlerFunc) {
	s.mux.HandleFunc(pattern, h)
}

// HandleReadOnly adds a GET route at path that answers only to credential,
// sent as "Authorization: Bearer <credential>", and not to the token (ADR
// 0031). The credential opens no other route: requireToken checks it only
// for path. Call it before Serve.
func (s *Server) HandleReadOnly(path, credential string, h http.HandlerFunc) {
	s.readOnly[path] = credential
	s.mux.HandleFunc("GET "+path, h)
}

// Broadcast sends ev to every open event channel. A tab that can't take it
// within a second is dropped; it reconnects and gets a fresh snapshot.
func (s *Server) Broadcast(ev any) {
	s.mu.Lock()
	conns := make([]*websocket.Conn, 0, len(s.conns))
	for c, t := range s.conns {
		if t.wants(ev) {
			conns = append(conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if err := wsjson.Write(ctx, c, ev); err != nil {
			_ = c.CloseNow() // the tab reconnects and gets a snapshot
		}
		cancel()
	}
}

// OnConnect sets a function to run (in its own goroutine) each time a tab
// opens its event channel. Call it before Serve.
func (s *Server) OnConnect(f func()) { s.onConnect = f }

// Tabs returns how many event channels are open.
func (s *Server) Tabs() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// NotifyingTabs returns how many open tabs can show notifications.
func (s *Server) NotifyingTabs() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, t := range s.conns {
		if t.notify {
			n++
		}
	}
	return n
}

// Serve blocks until the server is closed.
func (s *Server) Serve() error { return s.http.Serve(s.ln) }

// Close stops the server and drops every open event channel.
func (s *Server) Close() error {
	err := s.http.Close()
	// http.Server.Close does not touch hijacked connections. CloseNow, not
	// Close: Close waits up to 5 s per tab for the close handshake, which
	// would stall Ctrl+C. Tabs treat any close the same way.
	s.mu.Lock()
	for c := range s.conns {
		_ = c.CloseNow() // fails only if the tab already went away
	}
	s.mu.Unlock()
	return err
}

// handleAuth runs after requireToken accepted ?token=; it moves the token into
// a cookie so it doesn't stay in the address bar or browser history, then
// shows the screen at ?to=, or the Session list.
func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookie,
		Value:    s.token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, localPath(r.URL.Query().Get("to")), http.StatusSeeOther)
}

// localPath is to when it is a path on this server, such as a Session's
// screen that fh watch opens (#709), else "/". A URL with a host, or a
// path that a browser reads as one ("//host", "/\host"), would send the
// browser elsewhere with a link that holds the token.
func localPath(to string) string {
	u, err := url.Parse(to)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(to, "/") ||
		strings.HasPrefix(to, "//") || strings.Contains(to, `\`) {
		return "/"
	}
	return to
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	// An error here means the client went away; there is no one to tell.
	_ = json.NewEncoder(w).Encode(s.snapshot())
}

// snapshot is the full state a tab needs to render. Later tickets fill in
// Sessions and the Inbox; the lists must stay non-nil so they encode as [].
//
// launch lets a tab notice a restart. The cookie can't: a restarted fh opens a
// new tab whose cookie replaces the old one for every tab on that port, so an
// old tab would otherwise reconnect without noticing.
func (s *Server) snapshot() map[string]any {
	snap := map[string]any{
		"type":     "snapshot",
		"launch":   s.launch,
		"sessions": []any{},
		"inbox":    []any{},
	}
	if s.state != nil {
		for k, v := range s.state() {
			snap[k] = v
		}
	}
	return snap
}

// handleWS opens one tab's event channel. A browser always sends Origin on a
// WebSocket upgrade, and cookies ride along regardless of which page opened
// it, so the Origin check is what stops another web page from connecting.
// A request with the token in its Bearer header needs no Origin: a browser
// never sends that header itself. The token is checked here again, not only
// in requireToken, so the Origin check can't be skipped by a header alone.
// With ?session=<id> the channel carries the conversation events of that
// Session only (tab.wants); fh watch follows one Session so (#709).
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	got, hasBearer := bearer(r)
	if hasBearer && !s.validToken(got) || !hasBearer && !s.origins[r.Header.Get("Origin")] {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	// The Origin was checked above against the exact allowed list, or the
	// request carried the token in its header.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.CloseNow() // fails only if already closed
	}()

	ctx := conn.CloseRead(r.Context()) // the client sends nothing; commands are HTTP POSTs
	// Snapshot and registration happen under s.mu, which Broadcast also
	// takes: a change is either in the snapshot or sent as an event after
	// it, never sent before it and then overwritten by an older snapshot.
	s.mu.Lock()
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = wsjson.Write(wctx, conn, s.snapshot())
	cancel()
	q := r.URL.Query()
	if err == nil {
		// A tab connects with notify=1 when it has browser notification
		// permission; only those tabs can deliver a notification (#8).
		s.conns[conn] = tab{notify: q.Get("notify") == "1", follows: q.Has("session"), session: q.Get("session")}
	}
	s.mu.Unlock()
	if err != nil {
		return
	}
	// onConnect is for a tab that opens. A client that follows one Session
	// connects again each time it follows another (fh watch), and would
	// start a refresh of every Project each time.
	if s.onConnect != nil && !q.Has("session") {
		go s.onConnect()
	}
	<-ctx.Done()
}

func (s *Server) requireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if credential, ok := s.readOnly[r.URL.Path]; ok {
			got, _ := bearer(r)
			if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(credential)) != 1 {
				WriteError(w, http.StatusUnauthorized, "not authorised; this route needs fh's read-only credential")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		// A client next to fh, such as fh watch, sends the token in the
		// header instead of a cookie (#706, ADR 0031 amendment). A browser
		// never adds this header by itself, so a page on another site can't
		// forge it, and the Origin check below has nothing to add. A wrong
		// token there is refused even next to a good cookie: the header says
		// which credential the client means.
		if got, ok := bearer(r); ok {
			if !s.validToken(got) {
				WriteError(w, http.StatusUnauthorized, "not authorised; the Bearer token is not this fh's launch token")
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		api := strings.HasPrefix(r.URL.Path, "/api/")
		if !s.authorised(r) {
			if api {
				WriteError(w, http.StatusUnauthorized, "not authorised; run fh to open a new tab")
			} else {
				writeUnauthorised(w)
			}
			return
		}
		// SameSite=Strict already keeps the cookie off cross-site requests;
		// the Origin check is the second lock spec #1 asks for on anything
		// that changes state. Browsers always send Origin on a POST.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.origins[r.Header.Get("Origin")] {
			WriteError(w, http.StatusForbidden, "forbidden origin")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// WriteJSON answers an API request with v as JSON.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // an error means the client went away
}

// WriteError answers an API request with {"error": message}; the UI shows
// message as is.
func WriteError(w http.ResponseWriter, status int, message string) {
	WriteErrorWith(w, status, message, nil)
}

// bearer returns the credential in "Authorization: Bearer <credential>", and
// whether the request has such a header at all.
func bearer(r *http.Request) (string, bool) {
	return strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func (s *Server) authorised(r *http.Request) bool {
	if s.validToken(r.URL.Query().Get("token")) {
		return true
	}
	c, err := r.Cookie(s.cookie)
	return err == nil && s.validToken(c.Value)
}

func (s *Server) validToken(got string) bool {
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}
