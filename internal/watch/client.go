package watch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/coder/websocket"

	"github.com/philipsahli/fullharness/internal/app"
)

// errNotRunning: launch.json names no fh.
var errNotRunning = errors.New("no fh is running")

// ensure returns the fh that find names when it answers. When it doesn't
// answer but busy says it runs (fhBusy), ensure waits up to timeout for
// it rather than start a second fh. Else it starts one with
// start and waits up to timeout for an fh to answer. started says the fh
// that answers is the one ensure started: the started one may hand off to
// another. start returns the started fh's PID and a channel that gets its
// exit. A failed exit is reported at once instead of after timeout. A
// clean exit is no failure: that fh handed off to one that started at the
// same moment (a second fh watch) or that answered late, so ensure waits
// on for it. logs says where to read what the started fh printed, for the
// errors.
func ensure(find func() (app.Launch, bool), busy func(li app.Launch) bool, start func() (int, <-chan error, error), logs string, timeout time.Duration) (li app.Launch, started bool, err error) {
	li, ok := find()
	switch {
	case ok && li.Answers():
		return li, false, nil
	case ok && busy(li):
		named, pid := li, li.PID
		li, err := waitForFh(find, nil, func() bool { return busy(named) }, timeout)
		switch {
		case err == nil:
			return li, false, nil
		case !errors.Is(err, errFhGone):
			return app.Launch{}, false, fmt.Errorf("fh (pid %d) runs but didn't answer within %s; see %s", pid, timeout, logs)
		}
		// It stopped while ensure waited: start one.
	}
	pid, exited, err := start()
	if err != nil {
		return app.Launch{}, false, fmt.Errorf("start fh: %w", err)
	}
	li, err = waitForFh(find, exited, nil, timeout)
	if err != nil {
		return app.Launch{}, true, fmt.Errorf("%w; see %s", err, logs)
	}
	return li, li.PID == pid, nil
}

// errFhGone: the fh ensure waited for stopped.
var errFhGone = errors.New("fh stopped")

// waitForFh polls find until the fh it names answers, for up to timeout.
// exited, when not nil, gets the exit of an fh ensure started; running,
// when not nil, says whether the fh waited for still runs.
func waitForFh(find func() (app.Launch, bool), exited <-chan error, running func() bool, timeout time.Duration) (app.Launch, error) {
	deadline := time.After(timeout)
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case err := <-exited:
			if err != nil {
				return app.Launch{}, fmt.Errorf("fh stopped at its start (%w)", err)
			}
			exited = nil // a nil channel never sends: poll on
		case <-deadline:
			return app.Launch{}, fmt.Errorf("fh didn't answer within %s", timeout)
		case <-poll.C:
			if li, ok := find(); ok && li.Answers() {
				return li, nil
			}
			if running != nil && !running() {
				return app.Launch{}, errFhGone
			}
		}
	}
}

// client follows the fh that find names over /ws, the way a browser tab
// does, with the launch token in its Bearer header.
type client struct {
	find  func() (app.Launch, bool)
	retry time.Duration
	// ping is how often the client pings fh, and how long it waits for
	// the pong; zero is pingEvery.
	ping time.Duration
	// sub is the Session whose conversation to ask for (follow.go); nil
	// asks for every Session's, as a browser tab does.
	sub *subscription
}

// follow sends each /ws message to send as an eventMsg, and each change of
// the connection as a connMsg, until ctx ends. When the connection drops
// it says so and tries again every retry, reading launch.json each time:
// an fh that restarts has a new port and token. The first message on each
// connection is fh's snapshot, so a reconnect needs nothing else.
func (c *client) follow(ctx context.Context, send func(tea.Msg)) {
	var down time.Time
	attempt := 0
	for {
		connected, err := c.read(ctx, send)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errSwitch) {
			continue
		}
		if connected || down.IsZero() {
			down, attempt = time.Now(), 0
			send(connMsg{state: stateDisconnected, err: reason(err), at: down})
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.retry):
		}
		attempt++
		send(connMsg{state: stateReconnecting, attempt: attempt, err: reason(err), at: down})
	}
}

// read connects once and sends what fh sends until the connection drops.
// connected says whether it got that far.
func (c *client) read(ctx context.Context, send func(tea.Msg)) (connected bool, err error) {
	li, ok := c.find()
	if !ok {
		return false, errNotRunning
	}
	u := fmt.Sprintf("ws://127.0.0.1:%d/ws", li.Port)
	ctx, switched := c.watchSwitch(ctx, &u)
	defer switched()
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, resp, err := websocket.Dial(dctx, u,
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + li.Token}}})
	cancel()
	if err != nil {
		if context.Cause(ctx) == errSwitch {
			return false, errSwitch
		}
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			// Another program, or an fh with another token, holds the port.
			return false, fmt.Errorf("port %d answered %s", li.Port, resp.Status)
		}
		return false, errNotRunning
	}
	defer func() { _ = conn.CloseNow() }() // fails only if already closed
	conn.SetReadLimit(-1)                  // the snapshot is far over the 32 KiB default
	send(connMsg{state: stateConnected, port: li.Port})
	// stopPing stops keepAlive and returns its error; it can run twice.
	pctx, cancelPing := context.WithCancel(ctx)
	var pingErr error
	pinged := make(chan struct{})
	go func() { pingErr = c.keepAlive(pctx, conn); close(pinged) }()
	stopPing := func() error { cancelPing(); <-pinged; return pingErr }
	defer func() { _ = stopPing() }() // only a drop reports its error, below
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
			if context.Cause(ctx) == errSwitch {
				return true, errSwitch
			}
			if err := stopPing(); err != nil {
				return true, err
			}
			return true, errors.New("fh closed the connection")
		}
		send(eventMsg(b))
	}
}

// pingEvery is how often the client pings fh, and how long it waits for
// the pong. fh's /ws reads all the time (CloseRead), so it answers.
const pingEvery = 15 * time.Second

// keepAlive pings fh until ctx ends. A connection that went half-open
// (sleep, a network change) gets no close and no error on Read, only no
// pong: keepAlive then closes it, so Read fails and the client connects
// again. It returns that ping's error, nil when ctx ended.
func (c *client) keepAlive(ctx context.Context, conn *websocket.Conn) error {
	every := cmp.Or(c.ping, pingEvery)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		pctx, cancel := context.WithTimeout(ctx, every)
		err := conn.Ping(pctx)
		cancel()
		if err != nil && ctx.Err() == nil {
			_ = conn.CloseNow() // ends the Read; an error means it is closed already
			return fmt.Errorf("fh didn't answer a ping within %s", every)
		}
	}
}

func reason(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
