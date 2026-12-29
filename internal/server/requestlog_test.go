package server_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/server"
)

// waitBudget only guards against a hang; a test waits for a log line, not
// for a time.
const waitBudget = 60 * time.Second

// logLines receives every line the Server logs. A line is written after
// its request is answered, so a test waits for it.
type logLines chan string

func (l logLines) Write(p []byte) (int, error) {
	l <- string(p)
	return len(p), nil
}

func (l logLines) next(t *testing.T) string {
	t.Helper()
	select {
	case line := <-l:
		return line
	case <-time.After(waitBudget):
		t.Fatal("no log line")
		return ""
	}
}

// startLogged starts a Server that logs to the returned lines at level, with
// test routes that stand for fh's API.
func startLogged(t *testing.T, level slog.Level) (started, logLines) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	lines := make(logLines, 100)
	log := slog.New(slog.NewTextHandler(lines, &slog.HandlerOptions{Level: level}))
	ui := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>app</title>")}}
	const token = "launch-token"
	s := server.New(ln, token, ui, nil, log)
	s.Handle("POST /api/sessions/{id}/prompt", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	s.Handle("POST /api/sessions/{id}/viewing", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	s.Handle("POST /api/inbox/{id}/answer", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	s.Handle("POST /api/broken", func(w http.ResponseWriter, _ *http.Request) {
		server.WriteError(w, http.StatusInternalServerError, "disk is full")
	})
	s.Handle("GET /api/broken", func(w http.ResponseWriter, _ *http.Request) {
		server.WriteError(w, http.StatusBadGateway, "gh is down")
	})
	s.Handle("POST /api/refused", func(w http.ResponseWriter, _ *http.Request) {
		server.WriteErrorWith(w, http.StatusConflict, "checks are running", map[string]any{"reason": "checks"})
	})
	s.Handle("POST /api/prs/merge", func(w http.ResponseWriter, _ *http.Request) {
		server.LogAttrs(w, slog.String("project", "/first/guess"))
		server.LogAttrs(w, slog.String("project", "/repos/shop"), slog.Int("pr", 5))
		server.WriteError(w, http.StatusBadGateway, "gh failed")
	})
	go func() { _ = s.Serve() }() // returns an error once Close runs
	t.Cleanup(func() { _ = s.Close() })
	port := ln.Addr().(*net.TCPAddr).Port
	return started{origin: fmt.Sprintf("http://127.0.0.1:%d", port), port: port, token: token}, lines
}

// oneConn sends its requests one after the other on one connection, so the
// Server logs them in the order they were sent.
func oneConn(t *testing.T) *http.Client {
	t.Helper()
	tr := &http.Transport{MaxConnsPerHost: 1}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

// send makes a signed-in request from fh's own page and returns the status
// and body.
func (s started) send(t *testing.T, c *http.Client, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, s.origin+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: fmt.Sprintf("fh_token_%d", s.port), Value: s.token})
	req.Header.Set("Origin", s.origin)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close() // the body is already read
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func wantInLine(t *testing.T, line string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(line, p) {
			t.Errorf("log line %q: no %q", line, p)
		}
	}
}

func TestAnActionIsOneLineWithItsRouteSessionStatusAndDuration(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelInfo)

	s.send(t, oneConn(t), "POST", "/api/sessions/s-42/prompt", `{"text":"hello"}`)

	line := lines.next(t)
	wantInLine(t, line, "level=INFO", "msg=action", `route="POST /api/sessions/{id}/prompt"`, "session=s-42", "status=202", "ms=")
	if strings.Contains(line, "error=") {
		t.Errorf("log line %q: has error= for an action that worked", line)
	}
}

// The {id} of an Inbox answer is a permission request, not a Session.
func TestAnActionOutsideTheSessionRoutesNamesNoSession(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelInfo)

	s.send(t, oneConn(t), "POST", "/api/inbox/r-7/answer", `{}`)

	line := lines.next(t)
	wantInLine(t, line, `route="POST /api/inbox/{id}/answer"`, "status=204")
	if strings.Contains(line, "session=") {
		t.Errorf("log line %q: names a Session", line)
	}
}

func TestAFailedActionIsLoggedAtErrorWithTheMessageTheUIShows(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelInfo)

	s.send(t, oneConn(t), "POST", "/api/broken", `{}`)

	wantInLine(t, lines.next(t), "level=ERROR", "msg=action", `route="POST /api/broken"`, "status=500", `error="disk is full"`)
}

func TestARefusedActionStaysAtInfoAndKeepsItsMessageAndItsExtraFields(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelInfo)

	status, body := s.send(t, oneConn(t), "POST", "/api/refused", `{}`)

	if status != http.StatusConflict || !strings.Contains(body, `"reason":"checks"`) || !strings.Contains(body, `"error":"checks are running"`) {
		t.Errorf("answer %d %s, want 409 with error and reason", status, body)
	}
	wantInLine(t, lines.next(t), "level=INFO", "msg=action", "status=409", `error="checks are running"`)
}

// A handler names what the action was about on its own line (#476); a key
// it sets again keeps only the last value.
func TestAHandlerAddsAttributesToItsActionLine(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelInfo)

	s.send(t, oneConn(t), "POST", "/api/prs/merge", `{}`)

	line := lines.next(t)
	wantInLine(t, line, "msg=action", `route="POST /api/prs/merge"`, "project=/repos/shop", "pr=5", "status=502", `error="gh failed"`)
	if strings.Contains(line, "/first/guess") || strings.Count(line, "project=") != 1 {
		t.Errorf("log line %q: want project= once, with the last value", line)
	}
}

func TestAReadIsNotLoggedAtInfoUnlessItFailsWith5xx(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelInfo)
	c := oneConn(t)

	s.send(t, c, "GET", "/api/state", "")
	s.send(t, c, "GET", "/api/broken", "")

	// The first line is the failed read: the one before it left none.
	wantInLine(t, lines.next(t), "level=ERROR", "msg=request", `route="GET /api/broken"`, "status=502", `error="gh is down"`)
}

func TestAReadIsLoggedAtDebug(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelDebug)

	s.send(t, oneConn(t), "GET", "/api/state", "")

	wantInLine(t, lines.next(t), "level=DEBUG", "msg=request", `route="GET /api/state"`, "status=200")
}

// A tab reports the Session it shows on every focus.
func TestViewingASessionIsNotLoggedAtInfo(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelInfo)
	c := oneConn(t)

	s.send(t, c, "POST", "/api/sessions/s-1/viewing", `{}`)
	s.send(t, c, "POST", "/api/sessions/s-1/prompt", `{}`)

	wantInLine(t, lines.next(t), `route="POST /api/sessions/{id}/prompt"`)
}

func TestNoLineHoldsTheTokenTheQueryOrTheBody(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelDebug)
	c := oneConn(t)

	// Signed in by the token in the URL, as the first page load is. The
	// answer redirects to the page, which is a second request.
	s.send(t, c, "GET", "/auth?token="+s.token, "")
	s.send(t, c, "POST", "/api/sessions/s-1/prompt?note=query-marker", `{"text":"body-marker"}`)
	// Turned away by the token check, so no route was matched.
	resp := do(t, c, s.origin+"/api/state?token=wrong-token", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", resp.StatusCode)
	}

	const requests = 4
	for i := range requests {
		line := lines.next(t)
		for _, secret := range []string{s.token, "wrong-token", "query-marker", "body-marker"} {
			if strings.Contains(line, secret) {
				t.Errorf("log line %d %q: holds %q", i, line, secret)
			}
		}
		if i == requests-1 {
			wantInLine(t, line, `route="GET /api/state"`, "status=401", "error=")
		}
	}
}

// The upgrade takes over the connection, which it has to find behind the
// writer that records the answer.
func TestTheEventChannelStillOpens(t *testing.T) {
	t.Parallel()
	s, lines := startLogged(t, slog.LevelDebug)
	ctx, cancel := context.WithTimeout(context.Background(), waitBudget)
	defer cancel()
	header := http.Header{}
	header.Set("Origin", s.origin)
	header.Set("Cookie", fmt.Sprintf("fh_token_%d=%s", s.port, s.token))

	conn, resp, err := websocket.Dial(ctx, strings.Replace(s.origin, "http", "ws", 1)+"/ws", &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("open /ws: %v (status %d)", err, status)
	}
	_ = conn.CloseNow() // the tab goes away

	wantInLine(t, lines.next(t), "level=DEBUG", "msg=request", `route="GET /ws"`, "status=101")
}
