package watch

import (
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

// ensure returns the fh that find names when it answers. Else it starts
// one with start and waits up to timeout for an fh to answer; started says
// so. start returns a channel that gets the started fh's exit. A failed
// exit is reported at once instead of after timeout. A clean exit is no
// failure: that fh handed off to one that started at the same moment (a
// second fh watch) or that answered late, so ensure waits on for it.
// logs says where to read what the started fh printed, for the errors.
func ensure(find func() (app.Launch, bool), start func() (<-chan error, error), logs string, timeout time.Duration) (li app.Launch, started bool, err error) {
	if li, ok := find(); ok && li.Answers() {
		return li, false, nil
	}
	exited, err := start()
	if err != nil {
		return app.Launch{}, false, fmt.Errorf("start fh: %w", err)
	}
	deadline := time.After(timeout)
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case err := <-exited:
			if err != nil {
				return app.Launch{}, true, fmt.Errorf("fh stopped at its start (%w); see %s", err, logs)
			}
			exited = nil // a nil channel never sends: poll on
		case <-deadline:
			return app.Launch{}, true, fmt.Errorf("fh didn't answer within %s; see %s", timeout, logs)
		case <-poll.C:
			if li, ok := find(); ok && li.Answers() {
				return li, true, nil
			}
		}
	}
}

// client follows the fh that find names over /ws, the way a browser tab
// does, with the launch token in its Bearer header.
type client struct {
	find  func() (app.Launch, bool)
	retry time.Duration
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
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
			if context.Cause(ctx) == errSwitch {
				return true, errSwitch
			}
			return true, errors.New("fh closed the connection")
		}
		send(eventMsg(b))
	}
}

func reason(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
