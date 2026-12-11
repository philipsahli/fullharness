package watch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/coder/websocket"
)

// Endpoint is where an fh listens on 127.0.0.1, with its launch token, as
// its launch.json names them.
type Endpoint struct {
	Port  int
	Token string
}

// errNotRunning: launch.json names no fh.
var errNotRunning = errors.New("no fh is running")

// alive reports whether the fh at ep answers with its launch token. A
// launch.json left behind by an fh that stopped fails this check.
func alive(ep Endpoint) bool {
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/api/state", ep.Port), nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close() // only the status matters
	return resp.StatusCode == http.StatusOK
}

// ensure returns the fh that find names when it answers. Else it starts
// one with start and waits up to timeout for it to answer; started says
// so. start returns a channel that gets the fh's exit, so one that fails
// at its start is reported at once instead of after timeout.
func ensure(find func() (Endpoint, bool), start func() (<-chan error, error), timeout time.Duration) (ep Endpoint, started bool, err error) {
	if ep, ok := find(); ok && alive(ep) {
		return ep, false, nil
	}
	exited, err := start()
	if err != nil {
		return Endpoint{}, false, fmt.Errorf("start fh: %w", err)
	}
	deadline := time.After(timeout)
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case err := <-exited:
			return Endpoint{}, true, fmt.Errorf("fh stopped at its start (%v); its log is fh.log in its folder", err)
		case <-deadline:
			return Endpoint{}, true, fmt.Errorf("fh didn't answer within %s; its log is fh.log in its folder", timeout)
		case <-poll.C:
			if ep, ok := find(); ok && alive(ep) {
				return ep, true, nil
			}
		}
	}
}

// client follows the fh that find names over /ws, the way a browser tab
// does, with the launch token in its Bearer header.
type client struct {
	find  func() (Endpoint, bool)
	retry time.Duration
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
	ep, ok := c.find()
	if !ok {
		return false, errNotRunning
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, resp, err := websocket.Dial(dctx, fmt.Sprintf("ws://127.0.0.1:%d/ws", ep.Port),
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + ep.Token}}})
	cancel()
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			// Another program, or an fh with another token, holds the port.
			return false, fmt.Errorf("port %d answered %s", ep.Port, resp.Status)
		}
		return false, errNotRunning
	}
	defer func() { _ = conn.CloseNow() }() // the connection is done either way
	conn.SetReadLimit(-1)                  // the snapshot is far over the 32 KiB default
	send(connMsg{state: stateConnected, port: ep.Port})
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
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
