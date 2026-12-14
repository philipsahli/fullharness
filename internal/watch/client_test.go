package watch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/app"
)

// fakeFh serves /ws and /api/state like fh: it accepts only the Bearer
// launch token, sends the snapshot on /ws, and closes the connection when
// told to, as an fh that stops does.
type fakeFh struct {
	srv   *httptest.Server
	token string
	drop  chan struct{}
	once  sync.Once
	// slow: GET /api/state fails, as for an fh too busy to answer within
	// Answers' 2 s, and asked gets a value.
	slow  atomic.Bool
	asked chan struct{}
}

func newFakeFh(t *testing.T, token, launch string) *fakeFh {
	t.Helper()
	f := &fakeFh{token: token, drop: make(chan struct{}), asked: make(chan struct{}, 1)}
	snap := []byte(`{"type":"snapshot","launch":"` + launch + `","inbox":[],"autopilot":[],"prItems":[]}`)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		if f.slow.Load() {
			select {
			case f.asked <- struct{}{}:
			default: // one is pending already
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		// fh takes the token in either place; app.Launch.Answers sends
		// it in the query.
		if r.Header.Get("Authorization") != "Bearer "+token && r.URL.Query().Get("token") != token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(snap) // a write error means the client went away
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Origin") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }() // fails only if already closed
		if conn.Write(r.Context(), websocket.MessageText, snap) != nil {
			return
		}
		// Reads as fh does (internal/server, handleWS), which answers
		// the client's pings.
		select {
		case <-f.drop:
		case <-conn.CloseRead(r.Context()).Done():
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.stop)
	return f
}

// endpoint is the fake's launch.json.
func (f *fakeFh) endpoint() app.Launch {
	_, port, _ := net.SplitHostPort(f.srv.Listener.Addr().String()) // httptest listens on 127.0.0.1:<port>: it splits
	p, _ := strconv.Atoi(port)                                      // as above: the port is a number
	return app.Launch{PID: 1, Port: p, Token: f.token}
}

func (f *fakeFh) stop() {
	f.once.Do(func() {
		close(f.drop)
		f.srv.Close()
	})
}

// launchFile stands in for launch.json: what it names can change.
type launchFile struct {
	mu sync.Mutex
	ep app.Launch
	ok bool
}

func (l *launchFile) set(ep app.Launch, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ep, l.ok = ep, ok
}

func (l *launchFile) find() (app.Launch, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ep, l.ok
}

// next reads the next message the client sent, failing after a while.
func next(t *testing.T, msgs <-chan tea.Msg) tea.Msg {
	t.Helper()
	select {
	case m := <-msgs:
		return m
	case <-time.After(20 * time.Second):
		t.Fatal("the client sent nothing")
		return nil
	}
}

func wantConn(t *testing.T, msgs <-chan tea.Msg, state connState) connMsg {
	t.Helper()
	m, ok := next(t, msgs).(connMsg)
	if !ok || m.state != state {
		t.Fatalf("got %#v, want a connMsg with state %d", m, state)
	}
	return m
}

func wantSnapshot(t *testing.T, msgs <-chan tea.Msg, launch string) {
	t.Helper()
	m, ok := next(t, msgs).(eventMsg)
	var s state
	if !ok || !s.apply(m) || s.launch != launch {
		t.Fatalf("got %#v, want the snapshot of %s", m, launch)
	}
}

// fh stops, the window says so and retries; fh starts again on another
// port with another token, and the window attaches to it.
func TestClientReconnectsWhenFhRestarts(t *testing.T) {
	first := newFakeFh(t, "token-1", "launch-1")
	lf := &launchFile{}
	lf.set(first.endpoint(), true)
	msgs := make(chan tea.Msg, 100)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &client{find: lf.find, retry: 10 * time.Millisecond}
	done := make(chan struct{})
	go func() { c.follow(ctx, func(m tea.Msg) { msgs <- m }); close(done) }()

	if m := wantConn(t, msgs, stateConnected); m.port != first.endpoint().Port {
		t.Fatalf("connected to port %d, want %d", m.port, first.endpoint().Port)
	}
	wantSnapshot(t, msgs, "launch-1")

	lf.set(app.Launch{}, false) // fh removes launch.json as it stops
	first.stop()
	down := wantConn(t, msgs, stateDisconnected)
	if down.at.IsZero() || down.err == "" {
		t.Fatalf("disconnected without a time or a reason: %#v", down)
	}
	r := wantConn(t, msgs, stateReconnecting)
	if r.attempt != 1 || !r.at.Equal(down.at) {
		t.Fatalf("first retry: %#v, want attempt 1 since %v", r, down.at)
	}
	if r2 := wantConn(t, msgs, stateReconnecting); r2.attempt != 2 || r2.err == "" {
		t.Fatalf("second retry: %#v, want attempt 2 with the reason", r2)
	}

	second := newFakeFh(t, "token-2", "launch-2")
	lf.set(second.endpoint(), true)
	for {
		m := next(t, msgs)
		if cm, ok := m.(connMsg); ok && cm.state == stateReconnecting {
			continue
		}
		if cm, ok := m.(connMsg); !ok || cm.state != stateConnected || cm.port != second.endpoint().Port {
			t.Fatalf("got %#v, want connected to the new fh", m)
		}
		break
	}
	wantSnapshot(t, msgs, "launch-2")

	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("follow didn't return after its context ended")
	}
}

// A wrong token is refused: the client says why and keeps trying.
func TestClientWithAWrongToken(t *testing.T) {
	f := newFakeFh(t, "token-1", "launch-1")
	ep := f.endpoint()
	ep.Token = "stale"
	lf := &launchFile{}
	lf.set(ep, true)
	msgs := make(chan tea.Msg, 100)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &client{find: lf.find, retry: 10 * time.Millisecond}
	go c.follow(ctx, func(m tea.Msg) { msgs <- m })
	down := wantConn(t, msgs, stateDisconnected)
	if down.err == "" {
		t.Fatal("no reason given")
	}
	wantConn(t, msgs, stateReconnecting)
}

// A half-open connection (the laptop slept, the network changed) sends no
// close: the client finds it by a ping that gets no pong, says so and
// connects again. This fh accepts /ws and sends the snapshot, then never
// reads, so it never answers a ping.
func TestClientNoticesAConnectionThatStopsAnswering(t *testing.T) {
	conns := make(chan struct{}, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }() // done either way
		conns <- struct{}{}
		if conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"snapshot","launch":"l1"}`)) != nil {
			return
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String()) // httptest listens on 127.0.0.1:<port>: it splits
	p, _ := strconv.Atoi(port)                                    // as above: the port is a number
	msgs := make(chan tea.Msg, 100)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	t.Cleanup(func() { cancel(); wg.Wait() })
	c := &client{find: func() (app.Launch, bool) { return app.Launch{Port: p, Token: "t"}, true }, retry: 10 * time.Millisecond, ping: 20 * time.Millisecond}
	go func() { defer wg.Done(); c.follow(ctx, func(m tea.Msg) { msgs <- m }) }()

	wantConn(t, msgs, stateConnected)
	wantSnapshot(t, msgs, "l1")
	if down := wantConn(t, msgs, stateDisconnected); !strings.Contains(down.err, "ping") {
		t.Errorf("disconnected with %q, want the failed ping as the reason", down.err)
	}
	for range 2 {
		select {
		case <-conns:
		case <-time.After(20 * time.Second):
			t.Fatal("the client didn't connect again")
		}
	}
}

// alive is a busy check for ensure: the fh of each of pids runs but
// doesn't answer.
func alive(pids ...int) func(app.Launch) bool {
	return func(li app.Launch) bool { return slices.Contains(pids, li.PID) }
}

// launch.json is stale: its fh crashed, and its PID now belongs to
// another process (here this test's). Nothing listens on its port, and fh
// listens before it writes launch.json, so that fh doesn't run: ensure
// starts one at once instead of waiting for it.
func TestEnsureStartsFhWhenTheStalePIDRunsButThePortRefuses(t *testing.T) {
	gone := newFakeFh(t, "token-0", "launch-0")
	stale := gone.endpoint()
	stale.PID = os.Getpid()
	gone.stop()
	lf := &launchFile{}
	lf.set(stale, true)
	var f *fakeFh
	ep, started, err := ensure(lf.find, fhBusy, func() (int, <-chan error, error) {
		f = newFakeFh(t, "token-1", "launch-1")
		lf.set(f.endpoint(), true)
		return f.endpoint().PID, make(chan error), nil
	}, "the start log", 5*time.Second)
	if err != nil || !started || ep != f.endpoint() {
		t.Fatalf("ensure = %v, %v, %v; want the fh it started", ep, started, err)
	}
}

func noStart(t *testing.T) func() (int, <-chan error, error) {
	return func() (int, <-chan error, error) {
		t.Error("started an fh though one runs")
		return 0, nil, errors.New("no start")
	}
}

func TestEnsureAttachesToARunningFh(t *testing.T) {
	f := newFakeFh(t, "token-1", "launch-1")
	lf := &launchFile{}
	lf.set(f.endpoint(), true)
	ep, started, err := ensure(lf.find, alive(1), noStart(t), "the start log", time.Second)
	if err != nil || started || ep != f.endpoint() {
		t.Fatalf("ensure = %v, %v, %v; want the running fh", ep, started, err)
	}
}

// launch.json names an fh that no longer answers: ensure starts one and
// waits for it.
func TestEnsureStartsFhWhenNoneAnswers(t *testing.T) {
	gone := newFakeFh(t, "token-0", "launch-0")
	lf := &launchFile{}
	lf.set(gone.endpoint(), true)
	gone.stop()
	var f *fakeFh
	// The fh launch.json names is gone (pid 1 no longer runs); the one
	// ensure starts is pid 1 again.
	ep, started, err := ensure(lf.find, alive(), func() (int, <-chan error, error) {
		f = newFakeFh(t, "token-1", "launch-1")
		lf.set(f.endpoint(), true)
		return f.endpoint().PID, make(chan error), nil
	}, "the start log", 10*time.Second)
	if err != nil || !started || ep != f.endpoint() {
		t.Fatalf("ensure = %v, %v, %v; want the fh it started", ep, started, err)
	}
}

// The fh started hands off to one that started at the same moment (a
// second fh watch, or a busy fh that answered late) and exits 0. That is
// no failure: ensure waits on for the fh that runs. That fh is not the
// one ensure started, so the window doesn't say it started fh.
func TestEnsureWaitsOnAfterTheStartedFhHandsOff(t *testing.T) {
	lf := &launchFile{}
	f := newFakeFh(t, "token-1", "launch-1")
	ep, started, err := ensure(lf.find, alive(), func() (int, <-chan error, error) {
		exited := make(chan error)
		go func() {
			exited <- nil // ensure has read the clean exit
			lf.set(f.endpoint(), true)
		}()
		return 4242, exited, nil
	}, "the start log", 30*time.Second)
	if err != nil || started || ep != f.endpoint() {
		t.Fatalf("ensure = %v, %v, %v; want the fh that runs, not started by ensure", ep, started, err)
	}
}

// launch.json names an fh whose process runs but that doesn't answer
// within Answers' 2 s, as a busy fh may not: ensure waits for it rather
// than start a second fh.
func TestEnsureWaitsForASlowFh(t *testing.T) {
	f := newFakeFh(t, "token-1", "launch-1")
	f.slow.Store(true)
	go func() {
		<-f.asked // ensure asked once and got no answer
		f.slow.Store(false)
	}()
	lf := &launchFile{}
	lf.set(f.endpoint(), true)
	ep, started, err := ensure(lf.find, alive(f.endpoint().PID), noStart(t), "the start log", 30*time.Second)
	if err != nil || started || ep != f.endpoint() {
		t.Fatalf("ensure = %v, %v, %v; want the slow fh that runs", ep, started, err)
	}
}

func TestEnsureReportsAnFhThatExitsAtStart(t *testing.T) {
	lf := &launchFile{}
	_, _, err := ensure(lf.find, alive(), func() (int, <-chan error, error) {
		exited := make(chan error, 1)
		exited <- errors.New("exit status 1")
		return 4242, exited, nil
	}, "the start log", 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "the start log") {
		t.Fatalf("ensure: %v, want an error that names the start log", err)
	}
}
